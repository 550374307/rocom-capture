package server

import (
	"net/http"
	"strings"

	"github.com/whoisnian/rocom-capture/internal/gamedata"
	"github.com/whoisnian/rocom-capture/internal/scene"
)

// 大世界联机(二开新增)。
//
// 实测结论(2026-12-07): 在好友世界里同行时,服务器会把对方玩家的完整实体
// (ActorInfo.avatar)下发到本机 —— 这是浏览器要画对方角色/丢球/捕捉动画的刚需。
// 所以「好友在哪、在抓什么」全都拿得到,不需要观战。
//
// 本接口把这些数据整理成「联机」页要用的结构:
//   玩家列表(含牵手关系) + 同游捕捉记录 + 血脉/性格/奖牌展示字段。

// OnlinePlayer 是大世界联机页里的一位玩家。
type OnlinePlayer struct {
	Uin     uint64 `json:"uin"`
	Name    string `json:"name"`
	Level   int32  `json:"level"`
	X       int32  `json:"x"`
	Y       int32  `json:"y"`
	Z       int32  `json:"z,omitempty"`
	Heading int32  `json:"heading,omitempty"`
	OpenID  string `json:"openId,omitempty"`

	// 牵手/同行
	RelType   int32  `json:"relType,omitempty"`
	RelStatus int32  `json:"relStatus,omitempty"`
	RelName   string `json:"relName,omitempty"` // 关系文案(同行/拜访…)
	RelUin1   uint64 `json:"relUin1,omitempty"`
	RelUin2   uint64 `json:"relUin2,omitempty"`
	Together  bool   `json:"together,omitempty"` // 是否牵手同行

	// 他丢出的精灵(含血脉/性格/奖牌等展示字段)
	ThrowedPets []ThrowedPetView `json:"throwedPets,omitempty"`
	// 他的捕捉记录
	Catches []CatchView `json:"catches,omitempty"`

	InBattle    bool   `json:"inBattle,omitempty"`
	BattleState int32  `json:"battleState,omitempty"`
	ScenePets   int    `json:"scenePets,omitempty"`
	UpdatedMs   int64  `json:"updatedMs,omitempty"`
}

// ThrowedPetView 是玩家丢出的精灵(捕捉前可见的信息)。
type ThrowedPetView struct {
	Gid     uint64 `json:"gid,omitempty"`
	NpcID   uint32 `json:"npcId"`
	Name    string `json:"name,omitempty"`   // 种类名
	Species string `json:"species,omitempty"`
	Level   int32  `json:"level,omitempty"`
	// 捕捉前就可见的血脉/污染/奇异
	Blood     string `json:"blood,omitempty"`     // 血脉名(污染/奇异…)
	BloodID   uint32 `json:"bloodId,omitempty"`
	BloodSkills []BloodSkillView `json:"bloodSkills,omitempty"` // 血脉技能(奇异技能)
	Polluted  bool   `json:"polluted,omitempty"`  // 是否污染
	Shiny     bool   `json:"shiny,omitempty"`     // 是否异色
	Glass     string `json:"glass,omitempty"`     // 炫彩描述
	// 性格与加成
	Nature     string  `json:"nature,omitempty"`
	NaturePos  string  `json:"naturePos,omitempty"`  // +10% 维度名
	NatureNeg  string  `json:"natureNeg,omitempty"`  // -10% 维度名
	// 奖牌
	Medals []MedalView `json:"medals,omitempty"`
}

// BloodSkillView 是血脉技能展示项。
type BloodSkillView struct {
	ID   uint32 `json:"id"`
	Name string `json:"name"`
	Icon string `json:"icon,omitempty"`
}

// MedalView 是奖牌展示项。
type MedalView struct {
	ID   uint32 `json:"id"`
	Name string `json:"name"`
	Icon string `json:"icon,omitempty"`
}

// CatchView 是一次捕捉记录。
type CatchView struct {
	IsTogether   bool   `json:"isTogether,omitempty"`
	IsOwnerCatch bool   `json:"isOwnerCatch,omitempty"`
	RelatedUin   uint64 `json:"relatedUin,omitempty"`
	RelatedName  string `json:"relatedName,omitempty"`
	CatchedUin   uint64 `json:"catchedUin,omitempty"`
	CatchedName  string `json:"catchedName,omitempty"`
	PetName      string `json:"petName,omitempty"`
	CatchTime    int64  `json:"catchTime,omitempty"`
}

// 六维维度名(性格 +10%/-10% 用)。
var attrDimName = map[int32]string{
	1: "生命", 2: "物攻", 3: "魔攻", 4: "物防", 5: "魔防", 6: "速度",
}

// handleOnline 返回大世界联机视图(当前场景的玩家 + 同游捕捉)。
//
//	GET /api/online?account=UID:xxx
func (s *Server) handleOnline(w http.ResponseWriter, r *http.Request) {
	acc := s.acct(r)
	s.posMu.Lock()
	list := s.lastAvatars[acc]
	s.posMu.Unlock()

	players := []OnlinePlayer{}
	for _, a := range list {
		players = append(players, s.buildOnlinePlayer(a))
	}
	writeJSON(w, map[string]any{
		"account": acc,
		"players": players,
		"count":   len(players),
	})
}

// buildOnlinePlayer 把解析出的 avatar 转成展示结构(补齐名字/血脉/性格/奖牌)。
func (s *Server) buildOnlinePlayer(a scene.PlayAvatar) OnlinePlayer {
	p := OnlinePlayer{
		Uin: a.Uin, Name: a.Name, Level: a.Level,
		X: a.Pos.X, Y: a.Pos.Y, Z: a.Pos.Z, Heading: a.Heading,
		OpenID: a.OpenID,
		RelType: a.RelType, RelStatus: a.RelStatus,
		RelUin1: a.RelUin1, RelUin2: a.RelUin2,
		InBattle: a.InBattle, BattleState: a.BattleState,
		ScenePets: len(a.ScenePets),
	}
	// 牵手:DoubleTogetherStatus=2(DTS_TOGETHER) 且 subType=1(HOLD_HANDS)
	if a.RelStatus == 2 {
		p.Together = true
		p.RelName = "牵手同行"
	} else if a.RelStatus == 1 {
		p.RelName = "等待同行"
	}

	for _, tp := range a.ThrowedPets {
		p.ThrowedPets = append(p.ThrowedPets, s.buildThrowedPet(tp))
	}
	for _, c := range a.CatchRecord {
		cv := CatchView{CatchedUin: c.Gid}
		if c.CfgID != 0 {
			cv.PetName = s.db.Species(uint32(c.CfgID))
			if cv.PetName == "" {
				cv.PetName = petBaseName(s.db, uint32(c.CfgID))
			}
		}
		p.Catches = append(p.Catches, cv)
	}
	return p
}

// buildThrowedPet 补血脉/性格/奖牌(数据来自 gamedata,捕捉前即可见)。
//
// 关键: 野生宠在 AOI 实体里就带 blood_id 与 mutation_type,所以「奇异/污染」
// 在**没捕捉之前**就能看出来;血脉直接绑定 blood_skill,于是奇异技能也可知。
func (s *Server) buildThrowedPet(tp scene.PlayThrowedPet) ThrowedPetView {
	v := ThrowedPetView{Gid: tp.Gid, NpcID: tp.NpcID}
	cfg := int32(tp.NpcID)
	if cfg <= 0 {
		return v
	}
	if base, ok := s.db.NpcPetBase(uint32(cfg)); ok && base != 0 {
		v.Species = petBaseName(s.db, base)
	}
	if v.Species == "" {
		v.Species = s.db.Species(uint32(cfg))
	}
	v.Name = v.Species
	if tp.Level != 0 {
		v.Level = tp.Level
	}
	// 用 AOI 实体里见过的属性补全(投掷记录本身只有 gid+npcId)。
	// 注意: 这些是**那只宠物的实体**属性, 不是投掷瞬间专属; 同一 cfgId 会把
	// 最近一次见到的性格带出来, 属近似(服务器不给投掷物的个体属性)。
	if m, ok := s.PetMetaOf(cfg); ok {
		v.Nature, v.NaturePos, v.NatureNeg = s.natureFields(m.NatureID)
		if m.Mutation != 0 {
			v.Polluted = scene.IsPollutedMutation(m.Mutation)
			v.Shiny = m.Mutation&uint32(scene.MutationShiny) != 0
		}
		if m.GlassType != 0 {
			v.Glass = s.db.GlassDesc(m.GlassType, m.GlassValue)
		}
	}
	return v
}

// natureFields 把性格 id 转成「名称 / +10% 维度 / -10% 维度」。
// 三条都为空时说明该 id 不在 NATURE_CONF(1-30), 多半是服务器没下发。
func (s *Server) natureFields(natureID uint32) (name, pos, neg string) {
	if natureID == 0 {
		return "", "", ""
	}
	ni, ok := s.db.NatureInfoOf(natureID)
	if !ok {
		// 退回只查名字(短表)
		return s.db.Nature(natureID), "", ""
	}
	name = ni.Name
	if ni.Pos != 0 {
		pos = attrDimName[ni.Pos]
	}
	if ni.Neg != 0 {
		neg = attrDimName[ni.Neg]
	}
	return name, pos, neg
}

// fillPetMeta 把血脉/性格/奖牌补进展示结构。
//
// bloodID: npc_base.blood_id 或 PetData.blood_id(见 docs/map.md 的字段映射表);
// mutation: mutation_type 位标志(MDT_CHAOS 家族=污染);
// natureID: npc_base.nature 或 PetData.nature;
// medalIDs: 奖牌 id 列表(PetData.wear_medal_conf_id 等)。
func (s *Server) fillPetMeta(v *ThrowedPetView, bloodID uint32, mutation uint32, natureID uint32, medalIDs []uint32) {
	// 血脉(含奇异/污染)
	if bloodID != 0 {
		v.BloodID = bloodID
		if b, ok := s.db.BloodInfo(bloodID); ok {
			v.Blood = b.Name
			for _, sk := range b.Skills {
				v.BloodSkills = append(v.BloodSkills, BloodSkillView{ID: sk.ID, Name: sk.Name, Icon: sk.Icon})
			}
		} else {
			v.Blood = s.db.BloodName(bloodID)
		}
	}
	// 污染(变异位)
	if scene.IsPollutedMutation(mutation) {
		v.Polluted = true
		if v.Blood == "" {
			v.Blood = "污染"
		}
	}
	if mutation&uint32(scene.MutationShiny) != 0 {
		v.Shiny = true
	}
	// 性格 + 六维增减
	if natureID != 0 {
		if ni, ok := s.db.NatureInfoOf(natureID); ok {
			v.Nature = ni.Name
			if ni.Pos != 0 {
				v.NaturePos = attrDimName[ni.Pos]
			}
			if ni.Neg != 0 {
				v.NatureNeg = attrDimName[ni.Neg]
			}
		} else {
			v.Nature = s.db.Nature(natureID)
		}
	}
	// 奖牌
	for _, mid := range medalIDs {
		if m, ok := s.db.Medal(mid); ok && m.Name != "" {
			v.Medals = append(v.Medals, MedalView{ID: mid, Name: m.Name, Icon: s.db.MedalIcon(mid)})
		}
	}
}

// relTypeName 把 InteractInviteType 转中文。
func relTypeName(t int32) string {
	switch t {
	case 1:
		return "发起同行"
	case 2:
		return "请求同行"
	case 8:
		return "切磋"
	case 9:
		return "请求拜访"
	case 10:
		return "拉手"
	case 11:
		return "赠送精灵球"
	case 16:
		return "双人动作"
	}
	return ""
}

var _ = strings.TrimSpace

// petBaseName 取宠物形态名(baseConfId -> PetBase.Name)。
func petBaseName(db *gamedata.DB, base uint32) string {
	if pb, ok := db.PetBase(base); ok {
		return pb.Name
	}
	return ""
}

// SetLastAvatars 缓存某账号最近一次解析出的同世界玩家列表。
func (s *Server) SetLastAvatars(account string, list []scene.PlayAvatar) {
	if account == "" {
		return
	}
	s.posMu.Lock()
	defer s.posMu.Unlock()
	if s.lastAvatars == nil {
		s.lastAvatars = map[string][]scene.PlayAvatar{}
	}
	s.lastAvatars[account] = list
}

// PetMeta 是 AOI 实体里见过的宠物可见属性(供联机页补投掷宠信息)。
type PetMeta struct {
	CfgID     int32  `json:"cfgId"`
	Level     int32  `json:"level,omitempty"`
	NatureID  uint32 `json:"natureId,omitempty"`
	Mutation  uint32 `json:"mutation,omitempty"`
	GlassType int32  `json:"glassType,omitempty"`
	GlassValue int32 `json:"glassValue,omitempty"`
}

// SetPetMeta 记录 AOI 里宠物实体属性(由管线调用)。
func (s *Server) SetPetMeta(m PetMeta) {
	if m.CfgID == 0 {
		return
	}
	s.posMu.Lock()
	defer s.posMu.Unlock()
	if s.petMeta == nil {
		s.petMeta = map[int32]PetMeta{}
	}
	s.petMeta[m.CfgID] = m
}

// PetMetaOf 查某 cfgId 的可见属性。
func (s *Server) PetMetaOf(cfgID int32) (PetMeta, bool) {
	s.posMu.Lock()
	defer s.posMu.Unlock()
	m, ok := s.petMeta[cfgID]
	return m, ok
}
