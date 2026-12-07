package pipeline

import (
	"sync"
	"time"

	"github.com/whoisnian/rocom-capture/internal/scene"
	"github.com/whoisnian/rocom-capture/internal/server"
)

// 同世界其他玩家的累积状态(二开新增)。
//
// 服务器按 AOI 增量下发 avatar:一次移动更新只带变化的字段,
// 所以必须按 actorID 合并,不能每次整体覆盖,否则名字/关系会被空值冲掉。

var avatarMu sync.Mutex

// mergeAvatars 把新解析出的 avatar 合并进该账号的缓存并推给 server。
func (p *Pipeline) mergeAvatars(acc string, avs []scene.PlayAvatar) {
	if acc == "" || len(avs) == 0 {
		return
	}
	avatarMu.Lock()
	defer avatarMu.Unlock()

	if p.avatarCache == nil {
		p.avatarCache = map[string]map[uint64]*scene.PlayAvatar{}
	}
	byAcc := p.avatarCache[acc]
	if byAcc == nil {
		byAcc = map[uint64]*scene.PlayAvatar{}
		p.avatarCache[acc] = byAcc
	}

	for _, a := range avs {
		cur := byAcc[a.ActorID]
		if cur == nil {
			cp := a
			byAcc[a.ActorID] = &cp
			continue
		}
		// 增量合并: 只覆盖非零字段,坐标/朝向总是更新
		cur.Pos = a.Pos
		if a.Heading != 0 {
			cur.Heading = a.Heading
		}
		if a.Name != "" {
			cur.Name = a.Name
		}
		if a.Uin != 0 {
			cur.Uin = a.Uin
		}
		if a.Level != 0 {
			cur.Level = a.Level
		}
		if a.OpenID != "" {
			cur.OpenID = a.OpenID
		}
		if a.RelType != 0 {
			cur.RelType = a.RelType
		}
		if a.RelStatus != 0 {
			cur.RelStatus = a.RelStatus
		}
		if a.RelUin1 != 0 {
			cur.RelUin1 = a.RelUin1
		}
		if a.RelUin2 != 0 {
			cur.RelUin2 = a.RelUin2
		}
		if a.InBattle {
			cur.InBattle = true
		}
		if len(a.ThrowedPets) > 0 {
			cur.ThrowedPets = a.ThrowedPets
		}
		if len(a.CatchRecord) > 0 {
			cur.CatchRecord = append(cur.CatchRecord, a.CatchRecord...)
			if len(cur.CatchRecord) > 50 {
				cur.CatchRecord = cur.CatchRecord[len(cur.CatchRecord)-50:]
			}
		}
		if len(a.ScenePets) > 0 {
			cur.ScenePets = a.ScenePets
		}
	}

	// 导出扁平列表(按 actorID 稳定排序)
	out := make([]scene.PlayAvatar, 0, len(byAcc))
	for _, v := range byAcc {
		out = append(out, *v)
	}
	p.srv.SetLastAvatars(acc, out)
	_ = time.Now()
}

// PetMeta 是从 AOI 实体(npcs)里抓到的一只宠物的可见属性。
// 关键: 投掷记录(throwed_pet_infos)只有 gid+npcId, 不带性格/血脉;
// 但同一只宠物的实体(ActorInfo.npc)带 npc_base, 里面有 nature/mutation_type/glass。
// 所以按 npcId 建索引, 供联机页把「他丢出的精灵」补上性格。
type PetMeta struct {
	CfgID    int32  `json:"cfgId"`
	Name     string `json:"name,omitempty"`
	Level    int32  `json:"level,omitempty"`
	NatureID uint32 `json:"natureId,omitempty"`
	Mutation uint32 `json:"mutation,omitempty"`
	GlassType  int32 `json:"glassType,omitempty"`
	GlassValue int32 `json:"glassValue,omitempty"`
	Voice    int32  `json:"voice,omitempty"`
	BloodID  uint32 `json:"bloodId,omitempty"`
}

// RecordPetMeta 把 AOI 实体里野生宠的可见属性转交给 server 缓存(按 cfgId)。
func (p *Pipeline) RecordPetMeta(metas []PetMeta) {
	for _, m := range metas {
		if m.CfgID != 0 {
			p.srv.SetPetMeta(server.PetMeta{
				CfgID: m.CfgID, Level: m.Level,
				NatureID: m.NatureID, Mutation: m.Mutation,
				GlassType: m.GlassType, GlassValue: m.GlassValue,
			})
		}
	}
}


