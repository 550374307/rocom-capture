package server

import (
	"crypto/sha256"
	"encoding/json"
	"os"
	"path/filepath"
	"sync"

	"github.com/whoisnian/rocom-parse/pbdesc"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
)

var (
	descMu sync.Mutex // 保护 descDB 懒加载（失败**不缓存**，下次重试）
	descDB *pbdesc.DB
)

func descriptorDB() *pbdesc.DB {
	descMu.Lock()
	defer descMu.Unlock()
	if descDB != nil {
		return descDB
	}
	{
		dirs := []string{}
		if v := os.Getenv("ROCOM_PBDESC"); v != "" {
			dirs = append(dirs, v)
		}
		dirs = append(dirs, "/opt/rocom/pbdesc", "/opt/src/rocom-parse/build/pbdesc", "pbdesc")
		if exe, err := os.Executable(); err == nil {
			dirs = append(dirs, filepath.Join(filepath.Dir(exe), "pbdesc"))
		}
		for _, d := range dirs {
			if _, err := os.Stat(filepath.Join(d, "proto.desc.gz")); err != nil {
				continue
			}
			if db, err := pbdesc.Load(d); err == nil {
				descDB = db
				break
			}
		}
	}
	return descDB
}

// ---- 回合解码 ----
//
// 实现策略:protojson 先把整条 0x131a 解成 JSON(纯数据,无 protoreflect 类型陷阱),
// 再用 encoding/json 按字段名取值。之前用 protoreflect 手工遍历踩了一串 panic
// (list→enum、uint32→int 之类),这条路彻底放弃。

type RoundPet struct {
	PetID      int64       `json:"petId"`
	Pos        int64       `json:"pos"`
	HP         int64       `json:"hp"`
	MaxHP      int64       `json:"maxHp"`
	Shield     int64       `json:"shield"`
	Level      int64       `json:"level"`
	ConfID     int64       `json:"confId"`
	BaseConfID int64       `json:"baseConfId"`
	Name       string      `json:"name"`
	Species    string      `json:"species"` // 中文名(后端查 gamedata 填充)
	Gender     string      `json:"gender"`
	Types      []string    `json:"types"`
	BuffIDs    []int64     `json:"buffIds"`
	Buffs      []RoundBuff `json:"buffs,omitempty"`    // 显示用(名字+类型)
	IsEnemy    bool        `json:"isEnemy"`            // 是否敌方(PVP 判定)
	Img        string      `json:"img,omitempty"`      // 头像路径(/img/...)
	Portrait   string      `json:"portrait,omitempty"` // 立绘路径(Pet256)
}

// RoundBuff 是回合宠物身上的一个 buff 显示项。
type RoundBuff struct {
	ID   int64  `json:"id"`
	Name string `json:"name,omitempty"`
	Type int    `json:"type,omitempty"` // 1 正面 2 负面 3 特殊
	Icon string `json:"icon,omitempty"` // 图标 URL
}

type RoundDetail struct {
	Round     int32         `json:"round"`
	StateType int32         `json:"stateType"`
	State     string        `json:"state"`
	SeqNum    int64         `json:"seqNum"`
	Finished  bool          `json:"finished"`
	Pets      []RoundPet    `json:"pets"`
	Events    []string      `json:"events"`
	Actions   []RoundAction `json:"actions"`
}

// roundDecodeCache 缓存 decodeRound 的结果。
//
// 为什么必须缓存：decodeRound 对每条 raw 做 2 opcode × 33 trim × 13 start = 858 次
// proto.Unmarshal + protojson.Marshal。一场 30 回合的战斗，列表接口会对**每条**回合
// 都调一次 —— 2.5 万次反序列化，全部同步跑在 HTTP handler 里，且结果每次都在重算。
// raw 是不变的（回合快照写完不再改），所以按 raw 的哈希做键即可安全复用。
//
// 容量 256 是权衡：一场战斗几十回合，够放几场的量；每条结果几百字节到几 KB。
var roundDecodeCache = struct {
	mu    sync.Mutex
	data  map[[32]byte]*RoundDetail
	order [][32]byte // 简单 FIFO 淘汰，不解精确 LRU
	cap   int
}{data: map[[32]byte]*RoundDetail{}, cap: 256}

func roundCacheGet(key [32]byte) (*RoundDetail, bool) {
	roundDecodeCache.mu.Lock()
	defer roundDecodeCache.mu.Unlock()
	d, ok := roundDecodeCache.data[key]
	return d, ok
}

func roundCachePut(key [32]byte, d *RoundDetail) {
	roundDecodeCache.mu.Lock()
	defer roundDecodeCache.mu.Unlock()
	if _, exists := roundDecodeCache.data[key]; exists {
		return
	}
	if len(roundDecodeCache.order) >= roundDecodeCache.cap {
		old := roundDecodeCache.order[0]
		roundDecodeCache.order = roundDecodeCache.order[1:]
		delete(roundDecodeCache.data, old)
	}
	roundDecodeCache.data[key] = d
	roundDecodeCache.order = append(roundDecodeCache.order, key)
}

func decodeRound(raw []byte) *RoundDetail {
	if len(raw) == 0 {
		return nil
	}
	// raw 内容不变（回合快照写完不再改），按哈希缓存，避免同一份 raw 被反复解码。
	key := sha256.Sum256(raw)
	if d, ok := roundCacheGet(key); ok {
		return d
	}
	db := descriptorDB()
	if db == nil {
		return nil // 不缓存失败：pbdesc 可能稍后才就位
	}
	// 回合快照可能来自两种消息:0x131a(回合开始,state_info+队伍) 与
	// 0x1324(回合表现,perform_cmd 含伤害/技能/buff)。对每个候选都试解,
	// 取 JSON 最长的那个(信息最多)。
	var best []byte
	for _, op := range []uint16{0x131a, 0x1324} {
		md := db.FindOp(op)
		if md == nil {
			continue
		}
		for trim := 0; trim <= 32 && trim < len(raw); trim++ {
			for start := 0; start <= 12 && start < len(raw)-trim; start++ {
				seg := raw[start : len(raw)-trim]
				if len(seg) < 10 {
					continue
				}
				m := pbdesc.New(md)
				if err := proto.Unmarshal(seg, m.Interface()); err != nil {
					continue
				}
				js, err := protojson.MarshalOptions{EmitUnpopulated: false}.Marshal(m.Interface())
				if err != nil {
					continue
				}
				if len(js) > len(best) {
					best = js
				}
			}
		}
	}
	if len(best) == 0 {
		return nil
	}
	d := decodeRoundJSON(best)
	if d != nil {
		roundCachePut(key, d)
	}
	return d
}

func decodeRoundJSON(js []byte) *RoundDetail {
	var top struct {
		StateType  string          `json:"stateType"`
		StateInfo  json.RawMessage `json:"stateInfo"`
		PerformCmd json.RawMessage `json:"performCmd"`
	}
	if err := json.Unmarshal(js, &top); err != nil {
		return nil
	}
	d := &RoundDetail{State: top.StateType}

	var si struct {
		Round int32 `json:"round"`
	}
	_ = json.Unmarshal(top.StateInfo, &si)
	d.Round = si.Round

	var pc struct {
		SeqNum      int64             `json:"seqNum"`
		Round       int32             `json:"round"`
		Finished    bool              `json:"isBattleFinished"`
		PerformInfo []json.RawMessage `json:"performInfo"`
	}
	_ = json.Unmarshal(top.PerformCmd, &pc)
	d.SeqNum = pc.SeqNum
	d.Finished = pc.Finished
	if d.Round == 0 && pc.Round != 0 {
		d.Round = pc.Round // 0x1324 没有 state_info,回合号在 perform_cmd.round
	}

	collectActions(pc.PerformInfo, d)

	seen := map[int64]bool{}
	for _, pi := range pc.PerformInfo {
		var ev struct {
			Type       string          `json:"type"`
			DataUpdate json.RawMessage `json:"dataUpdate"`
		}
		if err := json.Unmarshal(pi, &ev); err != nil {
			continue
		}
		if ev.Type != "" {
			d.Events = append(d.Events, ev.Type)
		}
		if len(ev.DataUpdate) == 0 {
			continue
		}
		var du struct {
			Pet json.RawMessage `json:"pet"`
		}
		if err := json.Unmarshal(ev.DataUpdate, &du); err != nil || len(du.Pet) == 0 {
			continue
		}
		p := parseRoundPet(du.Pet)
		if p != nil && p.PetID != 0 && !seen[p.PetID] {
			seen[p.PetID] = true
			d.Pets = append(d.Pets, *p)
		}
	}
	if len(d.Pets) == 0 {
		d.Pets = nil
	}
	// 倒下的宠物:HP 归零(服务端在死亡帧不再下发当前血量)
	dead := map[int64]bool{}
	for _, a := range d.Actions {
		if a.Type == "deadInfo" && a.Target != 0 {
			dead[a.Target] = true
		}
	}
	for i := range d.Pets {
		if dead[d.Pets[i].PetID] {
			d.Pets[i].HP = 0
		}
	}
	return d
}

func parseRoundPet(raw json.RawMessage) *RoundPet {
	var p struct {
		Inside json.RawMessage `json:"battleInsidePetInfo"`
		Common json.RawMessage `json:"battleCommonPetInfo"`
	}
	if err := json.Unmarshal(raw, &p); err != nil {
		return nil
	}
	out := &RoundPet{}
	var ins struct {
		PetID      int64   `json:"petId"`
		Pos        int64   `json:"pos"`
		BattleAttr []int64 `json:"battleAttr"`
		Buffs      []struct {
			BuffID int64 `json:"buffId"`
		} `json:"buffs"`
	}
	if len(p.Inside) > 0 {
		_ = json.Unmarshal(p.Inside, &ins)
		out.PetID = ins.PetID
		out.Pos = ins.Pos
		// battleAttr 下标布局(与 battle-research 实测一致):
		// [0] 当前 HP 恒为 0(服务端不增量传当前值,见子代理报告)、[1] 最大 HP、
		// 末项最大护盾。因此 HP 取 [1](MaxHP) 同值显示,当前 HP 未知。
		if len(ins.BattleAttr) > 1 {
			out.MaxHP = ins.BattleAttr[1]
			out.HP = ins.BattleAttr[1]
		}
		if len(ins.BattleAttr) > 2 {
			out.Shield = ins.BattleAttr[len(ins.BattleAttr)-1]
		}
		for _, b := range ins.Buffs {
			out.BuffIDs = append(out.BuffIDs, b.BuffID)
		}
	}
	var com struct {
		ConfID       int64    `json:"confId"`
		BaseConfID   int64    `json:"baseConfId"`
		Name         string   `json:"name"`
		Level        int64    `json:"level"`
		Gender       int64    `json:"gender"`
		SkillDamType []string `json:"skillDamType"`
	}
	if len(p.Common) > 0 {
		_ = json.Unmarshal(p.Common, &com)
		out.ConfID = com.ConfID
		out.BaseConfID = com.BaseConfID
		out.Level = com.Level
		out.Types = com.SkillDamType
		// gender 是枚举 int:1 雄 2 雌(见 PetData)
		switch com.Gender {
		case 1:
			out.Gender = "♂"
		case 2:
			out.Gender = "♀"
		}
	}
	return out
}

// RoundAction 是回合内的一条战斗事件(技能释放/伤害/buff/死亡等)。
type RoundAction struct {
	Type       string `json:"type"`
	Caster     int64  `json:"caster,omitempty"`
	Target     int64  `json:"target,omitempty"`
	SkillID    int64  `json:"skillId,omitempty"`
	SkillName  string `json:"skillName,omitempty"`
	SkillIcon  string `json:"skillIcon,omitempty"` // 图标 URL
	SkillDesc  string `json:"skillDesc,omitempty"`
	SkillType  string `json:"skillType,omitempty"`
	Energy     int    `json:"energy,omitempty"`
	BuffID     int64  `json:"buffId,omitempty"`
	BuffName   string `json:"buffName,omitempty"`
	BuffType   int    `json:"buffType,omitempty"`
	BuffIcon   string `json:"buffIcon,omitempty"`
	IsCrit     bool   `json:"crit,omitempty"`
	IsHit      bool   `json:"hit,omitempty"`
	Restraint  int64  `json:"restraint,omitempty"`
	GroupID    int64  `json:"group,omitempty"`
	CastMoment int64  `json:"at,omitempty"`
	Amount     int64  `json:"amount,omitempty"`    // 伤害量(来自 petSyncInfo.damageResult)
	Original   int64  `json:"original,omitempty"`  // 原始伤害
	HPChange   int64  `json:"hpChange,omitempty"`  // HP 变化
	HPResult   int64  `json:"hpResult,omitempty"`  // 结算后 HP
	ShieldRes  int64  `json:"shieldRes,omitempty"` // 结算后护盾
	HasShield  bool   `json:"hasShield,omitempty"`
}

// collectActions 从 performInfo 提取全部战斗事件。
func collectActions(piRaw []json.RawMessage, d *RoundDetail) {
	for _, pi := range piRaw {
		var ev struct {
			Type       string          `json:"type"`
			GroupID    int64           `json:"groupId"`
			CastMoment int64           `json:"castMoment"`
			SkillCast  json.RawMessage `json:"skillCast"`
			DamageInfo json.RawMessage `json:"damageInfo"`
			BuffChange json.RawMessage `json:"buffChange"`
			DeadInfo   json.RawMessage `json:"deadInfo"`
			HealInfo   json.RawMessage `json:"healInfo"`
			ChangePet  json.RawMessage `json:"changePet"`
			SyncData   json.RawMessage `json:"syncData"`
		}
		if err := json.Unmarshal(pi, &ev); err != nil || ev.Type == "" {
			continue
		}
		base := RoundAction{Type: ev.Type, GroupID: ev.GroupID, CastMoment: ev.CastMoment}

		if len(ev.SkillCast) > 0 {
			var sc struct {
				CasterID int64           `json:"casterId"`
				TargetID json.RawMessage `json:"targetId"`
				SkillID  int64           `json:"skillId"`
			}
			if json.Unmarshal(ev.SkillCast, &sc) == nil {
				a := base
				a.Type = "skillCast"
				a.Caster, a.SkillID = sc.CasterID, sc.SkillID
				a.Target = firstInt(sc.TargetID)
				d.Actions = append(d.Actions, a)
			}
		}
		if len(ev.DamageInfo) > 0 {
			var di struct {
				CasterID  int64           `json:"casterId"`
				TargetID  json.RawMessage `json:"targetId"`
				IsCrit    json.RawMessage `json:"isCritical"`
				IsHit     bool            `json:"isHit"`
				Restraint json.RawMessage `json:"restraintType"`
				HasShield bool            `json:"hasShield"`
			}
			if json.Unmarshal(ev.DamageInfo, &di) == nil {
				a := base
				a.Type = "damageInfo"
				a.Caster = di.CasterID
				a.Target = firstInt(di.TargetID)
				a.IsCrit = firstBool(di.IsCrit)
				a.IsHit, a.Restraint, a.HasShield = di.IsHit, firstInt(di.Restraint), di.HasShield
				// 伤害数值在 performInfo[].syncData.petSyncInfo 里
				fillDamageAmount(ev.SyncData, a.Target, &a)
				d.Actions = append(d.Actions, a)
			}
		}
		if len(ev.BuffChange) > 0 {
			var bc struct {
				CasterID int64 `json:"casterId"`
				TargetID int64 `json:"targetId"`
				BuffID   int64 `json:"buffId"`
			}
			if json.Unmarshal(ev.BuffChange, &bc) == nil {
				a := base
				a.Type = "buffChange"
				a.Caster, a.Target, a.BuffID = bc.CasterID, bc.TargetID, bc.BuffID
				d.Actions = append(d.Actions, a)
			}
		}
		if len(ev.DeadInfo) > 0 {
			var dd struct {
				CasterID int64 `json:"casterId"`
				TargetID int64 `json:"targetId"`
			}
			if json.Unmarshal(ev.DeadInfo, &dd) == nil {
				a := base
				a.Type = "deadInfo"
				a.Caster, a.Target = dd.CasterID, dd.TargetID
				d.Actions = append(d.Actions, a)
			}
		}
		if len(ev.HealInfo) > 0 {
			var hi struct {
				CasterID int64 `json:"casterId"`
				TargetID int64 `json:"targetId"`
			}
			if json.Unmarshal(ev.HealInfo, &hi) == nil {
				a := base
				a.Type = "healInfo"
				a.Caster, a.Target = hi.CasterID, hi.TargetID
				d.Actions = append(d.Actions, a)
			}
		}
		if len(ev.ChangePet) > 0 {
			var cp struct {
				PlayerID    int64 `json:"playerId"`
				RestPetID   int64 `json:"restPetId"`
				BattlePetID int64 `json:"battlePetId"`
			}
			if json.Unmarshal(ev.ChangePet, &cp) == nil {
				a := base
				a.Type = "changePet"
				a.Caster, a.Target, a.SkillID = cp.PlayerID, cp.BattlePetID, cp.RestPetID
				d.Actions = append(d.Actions, a)
			}
		}
	}
}

// fillDamageAmount 从 performInfo.syncData.petSyncInfo 里取伤害数值。
// 一次伤害被拆成多条 petSyncInfo(damage/hp/shield),只取目标 petId 匹配且有值的键。
func fillDamageAmount(syncRaw json.RawMessage, targetID int64, a *RoundAction) {
	if len(syncRaw) == 0 || targetID == 0 {
		return
	}
	var sd struct {
		PetSync []json.RawMessage `json:"petSyncInfo"`
	}
	if json.Unmarshal(syncRaw, &sd) != nil {
		return
	}
	for _, ps := range sd.PetSync {
		var m struct {
			PetID        int64 `json:"petId"`
			DamageResult int64 `json:"damageResult"`
			Original     int64 `json:"originalDamage"`
			HPChange     int64 `json:"hpChange"`
			HPResult     int64 `json:"hpResult"`
			ShieldResult int64 `json:"shieldResult"`
		}
		if json.Unmarshal(ps, &m) != nil || m.PetID != targetID {
			continue
		}
		// 只有键真的存在才覆盖(见 battle-research 同款注释)
		var raw map[string]json.RawMessage
		if json.Unmarshal(ps, &raw) != nil {
			continue
		}
		if _, ok := raw["damageResult"]; ok {
			a.Amount = m.DamageResult
		}
		if _, ok := raw["originalDamage"]; ok {
			a.Original = m.Original
		}
		if _, ok := raw["hpChange"]; ok {
			a.HPChange = m.HPChange
		}
		if _, ok := raw["hpResult"]; ok {
			a.HPResult = m.HPResult
		}
		if _, ok := raw["shieldResult"]; ok {
			a.ShieldRes = m.ShieldResult
		}
	}
}

// firstInt 解析标量或数组的 int64 字段(protojson 对 repeated 输出数组)。
func firstInt(raw json.RawMessage) int64 {
	if len(raw) == 0 {
		return 0
	}
	if raw[0] == 91 { // [
		var arr []int64
		if json.Unmarshal(raw, &arr) == nil && len(arr) > 0 {
			return arr[0]
		}
		return 0
	}
	var v int64
	_ = json.Unmarshal(raw, &v)
	return v
}

// firstBool 解析标量或数组的 bool 字段。
func firstBool(raw json.RawMessage) bool {
	if len(raw) == 0 {
		return false
	}
	if raw[0] == 91 {
		var arr []bool
		if json.Unmarshal(raw, &arr) == nil && len(arr) > 0 {
			return arr[0]
		}
		return false
	}
	var v bool
	_ = json.Unmarshal(raw, &v)
	return v
}
