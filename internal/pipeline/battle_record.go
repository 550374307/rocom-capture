package pipeline

import (
	"log"

	"github.com/whoisnian/rocom-capture/internal/pet"
	"github.com/whoisnian/rocom-capture/internal/scene"
	"github.com/whoisnian/rocom-capture/internal/store"
	"github.com/whoisnian/rocom-parse/capture"
)

// 战斗落库:原设计只经 SSE 广播(type=battle)、不落库(docs/parsing.md 6),刷新页面即丢。
// 这里在广播的同时补一份持久化,供「回查遇到过什么」与后续离线分析/战斗重放。
//
// 三阶段与广播一一对应:enter 建行、reveal 补真身、end 写结束时刻。
// 任一步写库失败都只记日志,绝不打断抓包主流程。

// recordBattleEnter 在 0x1316 时建行,返回 battle_log 的行 id(失败为 0)。
// pp 是已经过 battleEnterPet/normalBattlePet 处理的展示用宠物:龙棋士时它的种类
// 已被替换成 battle_cfg 解出的真身,正是要记录的东西。
func (p *Pipeline) recordBattleEnter(acc string, m capture.Message, be *scene.BattleEnter, pp *pet.Pet, chess bool) int64 {
	b := &store.BattleEncounter{
		StartTime:   m.Time.Unix(),
		BattleCfgID: be.BattleCfgID,
		BattleMode:  be.BattleMode,
		Chess:       chess,
		Enemy:       battlePetOf(pp, be.EnemyBattleAttr),
	}
	// 我方队伍:enter 的 init_info.player_team(剩余可上场精灵条的数据源)。
	if owner, tps := scene.ParsePlayerTeam(m.AppBody); len(tps) > 0 {
		b.Owner = owner
		for _, tp := range tps {
			slot := store.BattleTeamSlot{
				PetID:      tp.PetID,
				ConfID:     tp.ConfID,
				BaseConfID: tp.BaseConfID,
				Level:      tp.Level,
				HP:         tp.HP,
				CurHP:      tp.CurHP,
			}
			if tp.ConfID != 0 {
				slot.Species = p.db.Species(tp.ConfID)
				if slot.Species == "" {
					if _, pb, ok := p.db.PetBaseOf(tp.ConfID); ok {
						slot.Species = pb.Name
					}
				}
			}
			b.Team = append(b.Team, slot)
		}
	}
	// RawBody 存解密后的 AppBody 原文(0x1316 通常十几 KB),供后续离线重放/逆向战斗逻辑。
	// 用原始字节而非重新编码的 JSON:不丢任何字段,pbdesc 随时可再解一次。
	b.RawBody = append([]byte(nil), m.AppBody...)
	id, err := p.st.For(acc).AddBattle(b)
	if err != nil {
		log.Printf("战斗落库失败(enter): %v", err)
		return 0
	}
	// 挂实时战斗状态:脚本高频轮询 /api/script/battle 时走内存,不必查库。
	p.srv.SetBattleLive(acc, true, id, int32(be.BattleCfgID), int32(be.BattleMode), 0, chess)
	return id
}

// recordBattleReveal 在护盾打破(0x131a reveal)时补齐真身。
func (p *Pipeline) recordBattleReveal(acc string, rowID int64, pp *pet.Pet) {
	if rowID == 0 || pp == nil {
		return
	}
	if err := p.st.For(acc).UpdateBattleReveal(rowID, battlePetOf(pp, nil)); err != nil {
		log.Printf("战斗落库失败(reveal): %v", err)
	}
}

// recordBattleEnd 在 0x132c 时写结束时刻。
func (p *Pipeline) recordBattleEnd(acc string, rowID int64, ts int64) {
	// 内存里的战斗状态**必须无条件清除**,不能被 rowID==0 挡掉。
	// rowID 为 0 表示 enter 阶段落库失败(AddBattle 出错),但战斗确实结束了;
	// 早前这里直接 return,导致 inBattle 永远停在 true —— 用户实测「游戏里已
	// 不在战斗、界面却一直显示战斗中」,根因就在这。
	// 落库仍只在有 rowID 时做(没有行可更新)。
	if rowID != 0 {
		if err := p.st.For(acc).FinishBattle(rowID, ts); err != nil {
			log.Printf("战斗落库失败(end): %v", err)
		}
	}
	p.srv.SetBattleLive(acc, false, rowID, 0, 0, 0, false)
}

// battlePetOf 把展示用 Pet 投影成精简的 BattlePet。
// attr 只在 enter 阶段给(用于护盾倍率判异色);reveal 阶段传 nil。
func battlePetOf(pp *pet.Pet, attr []int32) *store.BattlePet {
	if pp == nil {
		return nil
	}
	b := &store.BattlePet{
		ConfID:     pp.ConfID,
		BaseConfID: pp.BaseConfID,
		Species:    pp.Species,
		Level:      pp.Level,
		NatureID:   pp.NatureID,
		Nature:     pp.Nature,
		Gender:     pp.Gender,
		HeightM:    pp.HeightM,
		WeightKg:   pp.WeightKg,
		Voice:      pp.Voice,
		BloodID:    pp.BloodID,
		Shiny:      pp.Shiny,
	}
	// battle_attr:[1] 最大生命,末项最大护盾;护盾 = 生命 x 3 即异色(scene.BattleShieldShiny 同口径)。
	if len(attr) >= 2 {
		b.HpMax = attr[1]
		b.Shield = attr[len(attr)-1]
	}
	return b
}
