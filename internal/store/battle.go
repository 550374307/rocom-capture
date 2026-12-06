package store

import (
	"time"
	"database/sql"
	"encoding/json"
)

// BattleEncounter 是一场战斗的完整记录(见 internal/pipeline/battle.go 的广播)。
//
// 与 events 表不同,战斗数据原本只经 SSE 广播、不落库(docs/parsing.md 6):刷新页面就没了。
// 这里补一份持久化,供"回查遇到过什么"与后续离线分析/重放:
//   - enter 阶段记录敌方队伍的公开字段;龙棋士额外解开内部真身(种类/性格/异色)。
//   - reveal 阶段(护盾打破)补齐真实宠物的完整字段。
//   - end 阶段只更新结束时间与结果。
//
// phase 是一个累加器:enter 建行,reveal/end 更新同一行。
type BattleEncounter struct {
	ID          int64  `json:"id"`
	Account     string `json:"account"`
	StartTime   int64  `json:"startTime"`
	EndTime     int64  `json:"endTime"`
	BattleID    string `json:"battleId"`
	BattleCfgID uint32 `json:"battleCfgId"`
	BattleMode  uint32 `json:"battleMode"`
	// Chess 表示这是龙棋士(赛季奇遇)战斗:敌方本体是 conf 1646/base 9006,
	// 真身由 battle_cfg_id 查表得到;护盾倍率 3x 即异色。
	Chess bool `json:"chess"`
	// Enemy 是展示用敌方宠物(enter 阶段的公开信息;龙棋士时已被替换成真身种类)。
	Enemy *BattlePet `json:"enemy"`
	// Reveal 是护盾打破后服务器给出的完整真身(reveal 阶段才有)。
	Reveal *BattlePet `json:"reveal"`
	// Owner 是玩家昵称(enter 时 init_info.player_team.base.name,base64 编码)。
	Owner string `json:"owner,omitempty"`
	// Team 是我方队伍(enter 时 init_info.player_team.pets),用于展示剩余可上场精灵。
	Team []BattleTeamSlot `json:"team,omitempty"`
	// RawBody 是 0x1316 解密后的 AppBody 原始字节,供后续离线重放/逆向战斗逻辑。
	// 用原始字节而不是重新编码的 JSON:不丢字段,pbdesc 可随时再解一次。
	// 只在按 id 取单场时返回,列表里留空以免响应过大。
	RawBody []byte `json:"-"`
	RawLen  int    `json:"rawLen,omitempty"`
}

// BattleTeamSlot 是我方队伍里一只宠物的展示槽(剩余可上场精灵条)。
type BattleTeamSlot struct {
	PetID      int64  `json:"petId"`
	ConfID     uint32 `json:"confId"`
	BaseConfID uint32 `json:"baseConfId"`
	Species    string `json:"species"`
	Level      uint32 `json:"level"`
	HP         int32  `json:"hp"`
	CurHP      int32  `json:"curHp,omitempty"`
}

// BattlePet 是战斗里一只宠物的精简投影(字段取自 battle_common_pet_info)。
// 与 pet.Pet 分开:战斗里的宠物没有 gid(不是你的宠物)、也没有奖牌/盒位等。
// 类型跟随 pet.Pet:等级 uint32、性格/性别是已本地化的字符串、身高体重是米/千克。
type BattlePet struct {
	ConfID     uint32  `json:"confId"`
	BaseConfID uint32  `json:"baseConfId"`
	Species    string  `json:"species"`
	Level      uint32  `json:"level"`
	NatureID   uint32  `json:"natureId"`
	Nature     string  `json:"nature"`
	Gender     string  `json:"gender"`
	HeightM    float64 `json:"heightM"`
	WeightKg   float64 `json:"weightKg"`
	Voice      int32   `json:"voice"`
	BloodID    uint32  `json:"bloodId"`
	// HpMax / Shield 取自 battle_attr:[1] 为最大生命,末项为最大护盾。
	// 护盾 = 生命 x 3 即异色(x 2 普通),见 docs/parsing.md 6。
	HpMax  int32 `json:"hpMax"`
	Shield int32 `json:"shield"`
	// Shiny 是护盾倍率推出的异色判定(仅龙棋士战斗有意义)。
	Shiny bool `json:"shiny"`
}

// AddBattle 写入一场战斗的 enter 记录,返回行 id。
func (sc *Scoped) AddBattle(b *BattleEncounter) (int64, error) {
	enemy, _ := json.Marshal(b.Enemy)
	team, _ := json.Marshal(b.Team)
	raw := b.RawBody
	res, err := sc.db.Exec(`INSERT INTO battle_log(
account,start_time,end_time,battle_id,battle_cfg_id,battle_mode,chess,owner,team,enemy,reveal,raw)
VALUES(?,?,?,?,?,?,?,?,?,?,?,?)`,
		sc.account, b.StartTime, b.EndTime, b.BattleID, b.BattleCfgID, b.BattleMode,
		b2i(b.Chess), b.Owner, string(team), string(enemy), "", raw)
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

// UpdateBattleReveal 在护盾打破(reveal)时补齐真实宠物。
func (sc *Scoped) UpdateBattleReveal(id int64, p *BattlePet) error {
	data, _ := json.Marshal(p)
	_, err := sc.db.Exec(`UPDATE battle_log SET reveal=? WHERE id=? AND account=?`,
		string(data), id, sc.account)
	return err
}

// FinishBattle 记录战斗结束时刻。
func (sc *Scoped) FinishBattle(id int64, endTime int64) error {
	_, err := sc.db.Exec(`UPDATE battle_log SET end_time=? WHERE id=? AND account=?`,
		endTime, id, sc.account)
	return err
}

// ListBattles 返回本账号最近的战斗记录(按 id 倒序)。
func (sc *Scoped) ListBattles(limit, beforeID int, onlyChess bool) ([]*BattleEncounter, error) {
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	q := `SELECT id,start_time,end_time,battle_id,battle_cfg_id,battle_mode,chess,owner,team,enemy,reveal,raw
FROM battle_log WHERE account=?`
	args := []any{sc.account}
	if onlyChess {
		q += ` AND chess=1`
	}
	if beforeID > 0 {
		q += ` AND id < ?`
		args = append(args, beforeID)
	}
	q += ` ORDER BY id DESC LIMIT ?`
	args = append(args, limit)
	rows, err := sc.rdb.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*BattleEncounter
	for rows.Next() {
		var b BattleEncounter
		var owner, team, enemy, reveal string
		var raw []byte
		if err := rows.Scan(&b.ID, &b.StartTime, &b.EndTime, &b.BattleID, &b.BattleCfgID,
			&b.BattleMode, &b.Chess, &owner, &team, &enemy, &reveal, &raw); err != nil {
			return nil, err
		}
		b.Account = sc.account
		b.Owner = owner
		if team != "" && team != "null" {
			_ = json.Unmarshal([]byte(team), &b.Team)
		}
		if enemy != "" && enemy != "null" {
			var p BattlePet
			if json.Unmarshal([]byte(enemy), &p) == nil {
				b.Enemy = &p
			}
		}
		if reveal != "" && reveal != "null" {
			var p BattlePet
			if json.Unmarshal([]byte(reveal), &p) == nil {
				b.Reveal = &p
			}
		}
		b.RawLen = len(raw)
		out = append(out, &b)
	}
	return out, rows.Err()
}

// BattleByID 取单场战斗(含 raw,供离线分析)。
func (sc *Scoped) BattleByID(id int64) (*BattleEncounter, error) {
	var b BattleEncounter
	var owner, team, enemy, reveal string
	var raw []byte
	err := sc.rdb.QueryRow(`SELECT id,start_time,end_time,battle_id,battle_cfg_id,battle_mode,
chess,owner,team,enemy,reveal,raw FROM battle_log WHERE id=? AND account=?`, id, sc.account).
		Scan(&b.ID, &b.StartTime, &b.EndTime, &b.BattleID, &b.BattleCfgID, &b.BattleMode,
			&b.Chess, &owner, &team, &enemy, &reveal, &raw)
	if err == sql.ErrNoRows {
		return nil, nil // 不存在与出错要分开，否则调用方只能返回 500
	}
	if err != nil {
		return nil, err
	}
	b.Account = sc.account
	// owner / team 必须赋回：早前 Scan 到局部变量后只处理了 enemy/reveal，
	// 这两个被直接丢弃，导致单场战斗详情页永远显示空昵称、空队伍。
	b.Owner = owner
	if team != "" && team != "null" {
		_ = json.Unmarshal([]byte(team), &b.Team)
	}
	if enemy != "" && enemy != "null" {
		var p BattlePet
		if json.Unmarshal([]byte(enemy), &p) == nil {
			b.Enemy = &p
		}
	}
	if reveal != "" && reveal != "null" {
		var p BattlePet
		if json.Unmarshal([]byte(reveal), &p) == nil {
			b.Reveal = &p
		}
	}
	b.RawBody = raw
	b.RawLen = len(raw)
	return &b, nil
}

// OpenBattle 取该账号最近一场**未结束**的战斗(end_time=0)。
//
// 用途:服务重启后内存里的战斗状态(lastBattle)是空的,但 battle_log 里
// 那场没结束的战斗行还在。角色页/脚本据此兜底判断「是否在战斗中」,
// 否则重启后一律显示空闲 —— 而战斗其实正在进行(用户实测挂机时显示空闲)。
// 只认「最近一场未结束」:更早的残留行(异常断线留下的)不影响当前状态。
//
// 还要限时间(maxAgeSec):异常断线会留下 end_time=0 的残行,实测有挂着
// 几小时甚至几天的。只认**近期**开始的,避免把陈年残留当成当前战斗。
// 真实一场战斗 20~60 秒,挂机则可能几分钟,故上限给 30 分钟。
func (sc *Scoped) OpenBattle(maxAgeSec int64) (*BattleEncounter, error) {
	var b BattleEncounter
	var owner, team, enemy, reveal string
	var raw []byte
	err := sc.rdb.QueryRow(`SELECT id,start_time,end_time,battle_id,battle_cfg_id,battle_mode,
chess,owner,team,enemy,reveal,raw FROM battle_log
WHERE account=? AND end_time=0 AND start_time>=? ORDER BY id DESC LIMIT 1`, sc.account, time.Now().Unix()-maxAgeSec).
		Scan(&b.ID, &b.StartTime, &b.EndTime, &b.BattleID, &b.BattleCfgID, &b.BattleMode,
			&b.Chess, &owner, &team, &enemy, &reveal, &raw)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	b.Account = sc.account
	b.Owner = owner
	if team != "" && team != "null" {
		_ = json.Unmarshal([]byte(team), &b.Team)
	}
	if enemy != "" && enemy != "null" {
		var p BattlePet
		if json.Unmarshal([]byte(enemy), &p) == nil {
			b.Enemy = &p
		}
	}
	return &b, nil
}

// CountBattles 返回战斗记录总数。
func (sc *Scoped) CountBattles() (int, error) {
	var n int
	err := sc.rdb.QueryRow(`SELECT COUNT(*) FROM battle_log WHERE account=?`, sc.account).Scan(&n)
	return n, err
}
