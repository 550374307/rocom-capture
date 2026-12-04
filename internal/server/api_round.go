package server

import (
	"net/http"
	"strconv"
	"strings"

	"github.com/whoisnian/rocom-capture/internal/store"
)

// handleBattleRounds 返回某场战斗的全部回合快照(按回合升序),不含 raw。
//
// battle_log 只在进场时记一条,回合过程在 battle_round(二开新增):
// 每条 0x131a 一行,raw 是解密后的原始 protobuf。
func (s *Server) handleBattleRounds(w http.ResponseWriter, r *http.Request) {
	row, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		http.Error(w, "bad id", 400)
		return
	}
	list, err := s.store.For(s.acct(r)).ListBattleRounds(row)
	if err != nil {
		http.Error(w, err.Error(), 500)
		return
	}
	// 敌方公开信息(PVE 敌人在 enter 给过就不再逐回合下发),从 battle_log 拿。
	var enemyConf, enemyBase uint32
	var enemyPet *store.BattlePet
	if btl, err := s.store.For(s.acct(r)).BattleByID(row); err == nil && btl.Enemy != nil {
		enemyConf = uint32(btl.Enemy.ConfID)
		enemyBase = uint32(btl.Enemy.BaseConfID)
		enemyPet = btl.Enemy
	}
	// 列表里逐条附解码摘要(回合号/状态/在场宠物),前端表格直接渲染。
	// raw 本体不在这里返回(每条几 KB),要原文走 /api/battlerounds/{rid}。
	out := make([]map[string]any, 0, len(list))
	for _, b := range list {
		item := map[string]any{"id": b.ID, "round": b.Round, "stateType": b.StateType, "rawLen": b.RawLen}
		if full, err := s.store.For(s.acct(r)).BattleRoundByID(b.ID); err == nil {
			if d := decodeRound(full.Raw); d != nil {
				// 先补敌方 confId 再填名字,否则敌方缺 confId 时名字查不到。
				if enemyConf != 0 {
					fillEnemyConf(d, enemyConf, enemyBase)
					ensureEnemyPet(d, enemyConf, enemyBase, enemyPet)
				}
				s.enrichRound(d)
				item["decoded"] = d
			}
		}
		// 同一回合可能有多条(0x131a 回合开始 + 0x1324 回合表现),按回合号合并成一张卡。
		if len(out) > 0 {
			prev := out[len(out)-1]
			if pd, ok := prev["decoded"].(*RoundDetail); ok {
				if nd, ok2 := item["decoded"].(*RoundDetail); ok2 && pd.Round == nd.Round && nd.Round != 0 {
					// 合并: pets 去重取并集, actions 追加
					seen := map[int64]bool{}
					for _, pp := range pd.Pets {
						seen[pp.PetID] = true
					}
					for _, np := range nd.Pets {
						if !seen[np.PetID] {
							pd.Pets = append(pd.Pets, np)
						}
					}
					pd.Actions = append(pd.Actions, nd.Actions...)
					// 动作里引用的 petId 若不在 pets 中(如同一敌方的不同 battlePetId),
					// 用同侧已有宠物补齐,避免前端显示「宠402」。
					fillMissingPets(pd)
					// 合并后重新归零:新帧的 deadInfo 可能指向已存在的宠物
					dead := map[int64]bool{}
					for _, act := range pd.Actions {
						if act.Type == "deadInfo" && act.Target != 0 {
							dead[act.Target] = true
						}
					}
					for pi := range pd.Pets {
						if dead[pd.Pets[pi].PetID] {
							pd.Pets[pi].HP = 0
						}
					}
					if nd.Finished {
						pd.Finished = true
					}
					prev["rawLen"] = prev["rawLen"].(int) + item["rawLen"].(int)
					continue
				}
			}
		}
		out = append(out, item)
	}
	writeJSON(w, out)
}

// handleBattleRound 返回单个回合的原始字节(base64),供离线解析。
func (s *Server) handleBattleRound(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("rid"), 10, 64)
	if err != nil {
		http.Error(w, "bad id", 400)
		return
	}
	b, err := s.store.For(s.acct(r)).BattleRoundByID(id)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	// 附带解码结果:前端可直接展示等级/HP/系别,不必自己解 protobuf。
	d := decodeRound(b.Raw)
	if d != nil {
		s.enrichRound(d)
	}
	writeJSON(w, map[string]any{
		"round":   b,
		"rawBody": b.Raw,
		"decoded": d,
	})
}

// sdtNum 把系别枚举名(SDT_STONE)转成整数值(SkillDamType enum)。
var sdtNum = map[string]int32{
	"SDT_INVALID": 0, "SDT_NONE": 1, "SDT_COMMON": 2, "SDT_GRASS": 3,
	"SDT_FIRE": 4, "SDT_WATER": 5, "SDT_LIGHT": 6, "SDT_EARTH": 7,
	"SDT_STONE": 8, "SDT_ICE": 9, "SDT_DRAGON": 10, "SDT_ELECTRIC": 11,
	"SDT_TOXIC": 12, "SDT_INSECT": 13, "SDT_FIGHT": 14, "SDT_WING": 15,
	"SDT_MOE": 16, "SDT_GHOST": 17, "SDT_DEMON": 18, "SDT_MECHANIC": 19,
	"SDT_PHANTOM": 20, "SDT_RELAX": 21, "SDT_UNKNOW": 22, "SDT_GENERAL": 23,
}

// enrichRound 给解码结果补充中文名(物种/系别),前端直接渲染。
func (s *Server) enrichRound(d *RoundDetail) {
	// 动作:技能名(帧内 skillId = 技能 id x 100),buff 名与类型。
	for i := range d.Actions {
		a := &d.Actions[i]
		if a.SkillID > 100 {
			if si, ok := s.db.SkillInfoOf(uint32(a.SkillID / 100)); ok {
				a.SkillName = si.Name
				a.SkillDesc = cleanDesc(si.Desc)
				a.SkillType = si.Type
				a.Energy = si.Energy
				if si.Icon != "" {
					a.SkillIcon = "/img/skill/" + si.Icon + ".webp"
				}
			}
		}
		if a.BuffID != 0 {
			if bi, ok := s.db.BuffInfo(uint32(a.BuffID)); ok {
				a.BuffName = bi.Name
				a.BuffType = bi.Type
				if bi.Icon != "" {
					a.BuffIcon = "/img/buff/" + bi.Icon + ".webp"
				}
			}
		}
	}
	for i := range d.Pets {
		p := &d.Pets[i]
		// 形态名:优先用 baseConfId(petbase 基底,如 5053 深渊罗隐),
		// 因为 confId 是皮肤/个体实例,imageBase 归并会指向皮肤基底(3014)而非 petbase。
		if p.BaseConfID != 0 {
			if pb, ok := s.db.PetBase(uint32(p.BaseConfID)); ok && pb.Name != "" {
				p.Species = pb.Name
			}
			if img := s.db.PetImageByBase(uint32(p.BaseConfID), false); img.Head != "" {
				p.Img = "/img/" + img.Head
				if img.PortraitSmall != "" {
					p.Portrait = "/img/" + img.PortraitSmall
				}
			}
		}
		if p.Species == "" && p.ConfID != 0 {
			if _, pb, ok := s.db.PetBaseOf(uint32(p.ConfID)); ok && pb.Name != "" {
				p.Species = pb.Name
			} else {
				p.Species = s.db.Species(uint32(p.ConfID))
			}
		}
		if p.Img == "" && p.ConfID != 0 {
			if img := s.db.PetImage(uint32(p.ConfID), false); img.Head != "" {
				p.Img = "/img/" + img.Head
				if p.Portrait == "" && img.PortraitSmall != "" {
					p.Portrait = "/img/" + img.PortraitSmall
				}
			}
		}
		// buff 显示:名字+类型
		for _, bid := range p.BuffIDs {
			rb := RoundBuff{ID: bid}
			if bi, ok := s.db.BuffInfo(uint32(bid)); ok {
				rb.Name = bi.Name
				rb.Type = bi.Type
				if bi.Icon != "" {
					rb.Icon = "/img/buff/" + bi.Icon + ".webp"
				}
			}
			p.Buffs = append(p.Buffs, rb)
		}
		// 系别:枚举名转整数再查中文
		var cn []string
		for _, t := range p.Types {
			if n, ok := sdtNum[t]; ok {
				if name := s.db.SkillDamType(n); name != "" {
					cn = append(cn, name)
				}
			}
		}
		if len(cn) > 0 {
			p.Types = cn
		}
	}
}

// fillEnemyConf 给缺 confId 的敌方宠物(confId=0 或 petId>=400)补上 battle_log 里的公开 confId。
func fillEnemyConf(d *RoundDetail, enemyConf, enemyBase uint32) {
	if enemyConf == 0 || d == nil {
		return
	}
	for i := range d.Pets {
		p := &d.Pets[i]
		// 敌方判定:petId >= 400(玩家 1~5,敌方 401 起)。
		if p.ConfID == 0 && p.PetID >= 400 {
			p.ConfID = int64(enemyConf)
			p.BaseConfID = int64(enemyBase)
		}
	}
}

// ensureEnemyPet 若回合里没有敌方宠物(PVE 敌人在 enter 给过就不再逐回合下发),
// 用 battle_log 的 enemy 补一只(HP 用其 hpMax 满血占位,等级/系别齐全)。
func ensureEnemyPet(d *RoundDetail, enemyConf, enemyBase uint32, enemy *store.BattlePet) {
	if enemyConf == 0 || d == nil {
		return
	}
	for _, p := range d.Pets {
		if p.PetID >= 400 || (enemyBase != 0 && p.BaseConfID == int64(enemyBase)) {
			return // 已有敌方
		}
	}
	rp := RoundPet{PetID: 401, ConfID: int64(enemyConf), BaseConfID: int64(enemyBase), IsEnemy: true}
	if enemy != nil {
		rp.Species = enemy.Species
		rp.Level = int64(enemy.Level)
		rp.MaxHP = int64(enemy.HpMax)
		rp.HP = int64(enemy.HpMax)
		rp.Shield = int64(enemy.Shield)
		rp.Gender = enemy.Gender
	}
	d.Pets = append(d.Pets, rp)
}

// cleanDesc 去掉技能描述里的富文本标签(<desc_id=1017>..</>),保留可读文字。
func cleanDesc(s string) string {
	if s == "" {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == 60 {
			if j := strings.IndexByte(s[i:], 62); j >= 0 {
				i += j
				continue
			}
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

// fillMissingPets 把动作里引用但 pets 缺失的 petId 补上(副本,species 沿用同侧同名宠物)。
func fillMissingPets(d *RoundDetail) {
	if d == nil || len(d.Pets) == 0 {
		return
	}
	have := map[int64]bool{}
	for _, p := range d.Pets {
		have[p.PetID] = true
	}
	// 收集动作里引用的 id
	need := map[int64]bool{}
	for _, a := range d.Actions {
		if a.Caster != 0 {
			need[a.Caster] = true
		}
		if a.Target != 0 {
			need[a.Target] = true
		}
	}
	for id := range need {
		if have[id] {
			continue
		}
		// 找同侧模板:id>=300 视为敌方
		var tpl *RoundPet
		for i := range d.Pets {
			p := &d.Pets[i]
			isEnemy := p.IsEnemy || p.PetID >= 400 || p.PetID >= 300
			if isEnemy == (id >= 300) {
				tpl = p
				break
			}
		}
		if tpl == nil {
			continue
		}
		cp := *tpl
		cp.PetID = id
		d.Pets = append(d.Pets, cp)
	}
}
