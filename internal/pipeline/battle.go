package pipeline

import (
	"google.golang.org/protobuf/proto"

	"github.com/whoisnian/rocom-capture/internal/pb"
	"github.com/whoisnian/rocom-capture/internal/pet"
	"github.com/whoisnian/rocom-capture/internal/scene"
	"github.com/whoisnian/rocom-parse/capture"
	"github.com/whoisnian/rocom-parse/gcp"
)

// 捕获事件页的「战斗信息」行:跟踪当前连接正在进行的战斗,数据只在前端 localStorage,
// 后端不落库、不持久化。三个阶段:
//
//	enter  0x1316:进战斗,普通对战直接展示敌方第一只宠物;若敌方是赛季奇遇的龙棋士
//	               (1646/9006),用 battle_cfg_id 查 BATTLE_CONF 得到真正的宠物种类,
//	               等级/性别/身高/体重/声音/性格取自龙棋士的 battle_common_pet_info,
//	               这几项与最终捕捉一致(见 docs/parsing.md),拼一只合成 Pet 推给前端。
//	               异色按敌方护盾预判:最大护盾 = 最大生命 × 3 即异色(× 2 普通),
//	               进战斗就展示异色头像与标记;普通对战的性格不能提前确定,清掉由前端
//	               显示未知;处于污染状态的血脉也是临时的(捕捉后变回种族血脉),同样不展示。
//	reveal 0x131a:龙棋士的护盾打破,敌方 401 号位从龙棋士变成真宠物;推完整 Pet(种类/
//	               性格/血脉/异色/污染/奇异),这些字段也已经与最终捕捉一致。普通对战若是
//	               污染个体,污染位清零时也推一次(阶段变已打破),但血脉仍不展示。
//	end    0x132c:战斗结束,只推 stage=end,前端置灰并保留上一份数据。
type battleState struct {
	chess    bool // 赛季奇遇龙棋士战斗(才有 battle_cfg)
	polluted bool // 普通对战且进战斗时处于污染状态:等 0x131a 的污染位清零
	revealed bool
	// rowID 是 battle_log 里本场的行 id(0 表示没落库,例如写库失败)。
	// 战斗数据原本只广播不落库(见 docs/parsing.md 6),这里补一份持久化供回查与离线分析。
	rowID int64
}

const (
	chessNpcConf = 1646 // MONSTER_CONF/PET_CONF:龙棋士
	chessPetBase = 9006 // PETBASE_CONF:龙棋士
)

// handleBattleInfo 处理 0x1316/0x131a/0x132c,对每场战斗广播 "battle";PVP 整场不推。
func (p *Pipeline) handleBattleInfo(m capture.Message, acc string) {
	if m.Direction != gcp.S2C {
		return
	}
	cs := p.conn(m.Session)
	// 战斗相关包(进战/回合/表现/结算)到达时记一次活性:
	// 有些玩法(周挑战等)结束时不下发 0x132c,只靠「多久没有战斗流量」兜底。
	switch m.Opcode {
	case scene.OpBattleEnterNotify, scene.OpBattleRoundStartNotify,
		scene.OpBattleCmdSyncNotify, scene.OpBattlePerformStart, scene.OpBattleFinishNotify:
		p.srv.TouchBattleActivity(acc)
	}
	switch m.Opcode {
	case scene.OpBattleEnterNotify:
		be, ok := scene.ParseBattleEnter(m.AppBody)
		if !ok || scene.IsPVP(be.BattleMode) {
			cs.battle = nil
			return
		}
		// 赛季奇遇的龙棋士:种类查 battle_cfg,性格/等级/性别/身高/体重/声音取它身上
		// (这些与最终捕捉一致)。普通对战直接用敌方宠物,但性格不可提前确定,清掉由前端显示未知。
		chess := be.Enemy.GetConfId() == chessNpcConf && be.Enemy.GetBaseConfId() == chessPetBase
		cfg, hasCfg := p.db.BattleCfg(be.BattleCfgID)
		chess = chess && hasCfg && cfg.PetConf != 0
		var pp *pet.Pet
		var polluted bool
		if chess {
			pp = p.battleEnterPet(be.Enemy, cfg.PetConf, scene.BattleShieldShiny(be.EnemyBattleAttr))
		} else {
			pd, _ := proto.Clone(be.Enemy).(*pb.PetData)
			if pd == nil {
				pd = &pb.PetData{}
			}
			polluted = scene.IsPollutedMutation(pd.GetMutationType())
			pp = p.normalBattlePet(pd, polluted)
		}
		pet.FillDerived(p.db, pp)
		cs.battle = &battleState{chess: chess, polluted: polluted}
		cs.battle.rowID = p.recordBattleEnter(acc, m, be, pp, chess)
		p.srv.Hub().Broadcast("battle", acc, map[string]any{
			"stage": "enter", "revealed": false,
			"time": m.Time.Unix(), "species": pp.Species, "pet": pp,
		})
	case scene.OpBattleRoundStartNotify, scene.OpBattlePerformStart:
		if cs.battle == nil {
			return
		}
		// 每个回合都落一份原始快照(battle_log 只有进场那一条,回合过程全靠这里)。
		// 0x131a 是回合开始(双方队伍快照),0x1324 是回合表现(伤害/技能/buff 全量)。
		// 两种都落库,后端解码时按 opcode 各自解析,合起来才是完整回合。
		// 与 reveal 无关:即使本回合已推过 reveal 也要记,回放才完整。
		p.recordBattleRound(acc, cs.battle.rowID, m)
		if m.Opcode == scene.OpBattlePerformStart {
			return // 0x1324 只有表现数据,不做 reveal/队伍解析
		}
		// reveal 只在两种情况下需要:龙棋士护盾破后宠物现身;普通污染对战把污染打掉。
		// 之后的回合都会带同一只宠物,只推第一次,避免重复刷新前端。
		if cs.battle == nil || cs.battle.revealed {
			return
		}
		var pp *pet.Pet
		switch {
		case cs.battle.chess:
			pd := scene.ParseBattleRoundReveal(m.AppBody)
			if pd == nil {
				return
			}
			pp = pet.ToPet(pd, p.db)
		case cs.battle.polluted:
			pd := scene.ParseBattleRoundReveal(m.AppBody)
			if pd == nil || scene.IsPollutedMutation(pd.GetMutationType()) {
				return // 污染还没打破,等下一回合
			}
			// 破污染后血脉字段仍是污染血脉(实测 23),捕捉时才知道种族血脉(实测 9),先不展示。
			pp = p.normalBattlePet(pd, true)
		default:
			return
		}
		cs.battle.revealed = true
		pet.FillDerived(p.db, pp)
		p.recordBattleReveal(acc, cs.battle.rowID, pp)
		p.srv.Hub().Broadcast("battle", acc, map[string]any{
			"stage": "reveal", "revealed": true,
			"time": m.Time.Unix(), "species": pp.Species, "pet": pp,
		})
	case scene.OpBattleFinishNotify:
		if cs.battle == nil {
			// 这条连接没有挂上战斗状态(服务重启过、或 0x1316 解析失败走过 PVP 分支),
			// 但结算包到了 —— 内存里的 inBattle 必须清,否则状态永久卡在「战斗中」。
			p.srv.SetBattleLive(acc, false, 0, 0, 0, 0, false)
			return
		}
		// 兜底:龙棋士正常已从 0x131a 推过 reveal,只有没等到时才用结算里的 PetData 补一份。
		// 结算的 caught PetData 可能带捕捉球附加的炫彩(棱镜球),故仅作兜底。
		// 普通对战不用兜底:enter 已有敌方宠物,结算里的性格/炫彩是捕捉时才确定的。
		if cs.battle.chess && !cs.battle.revealed {
			if pd := scene.ParseBattleCaught(m.AppBody); pd != nil && pd.GetBaseConfId() != chessPetBase {
				pp := pet.ToPet(pd, p.db)
				pet.FillDerived(p.db, pp)
				p.recordBattleReveal(acc, cs.battle.rowID, pp)
				p.srv.Hub().Broadcast("battle", acc, map[string]any{
					"stage": "reveal", "revealed": true,
					"time": m.Time.Unix(), "species": pp.Species, "pet": pp,
				})
			}
		}
		p.recordBattleEnd(acc, cs.battle.rowID, m.Time.Unix())
		p.srv.Hub().Broadcast("battle", acc, map[string]any{"stage": "end", "time": m.Time.Unix()})
		cs.battle = nil
	}
}

// normalBattlePet 把普通对战的敌方 PetData 转成展示用 Pet。
//
// 性格: **实测服务器在战斗包里不下发**(解 12694 字节的进场 raw, PetData.nature 全为 0),
// 所以这里清不清都是空。为防将来服务器改成下发占位常量, 用「效果交叉验证」判别:
//   - 真实性格一定伴随 attribute_info 里某两维的 ±1 增减;
//   - 占位值(文档记录的 30)没有对应的 ±1。
// 换句话说: 有增减才认, 没增减就当未知。
// (docs/map.md:373 记录 npc_base.nature 对 26 只野生宠恒为 30 占位;
//  docs/parsing.md:172 实测污染小电企鹅进战斗 nature=30、捕捉后 nature=21。)
//
// 血脉: 处于污染状态(MDT_CHAOS)时是临时的污染血脉, 捕捉后会变回种族血脉
// (实测污染小电企鹅: 23→电 9), 故 hideBlood 时清空。
func (p *Pipeline) normalBattlePet(pd *pb.PetData, hideBlood bool) *pet.Pet {
	if !natureHasEffect(pd) {
		pd.Nature = nil
	}
	if hideBlood {
		pd.BloodId = nil
	}
	return pet.ToPet(pd, p.db)
}

// natureHasEffect 判断 PetData 里的 nature 是不是**真实**性格。
//
// 依据(实测 + 协议): 真实性格必然配一套完整的六维个体数据 ——
//   attribute_info 六维的 total_race/talent/base_value 都有值;
//   PetAttributeData 本身没有 nature 字段, ±10% 是客户端按 NATURE_CONF 现算的。
// 服务器在野生/战斗侧只下发占位常量, 且**不带 attribute_info**,
// 所以「六维有真实值」就是「性格是真的」的可靠判据。
//
// 这样无论占位值换成几号性格, 都不会把占位当真性格展示。
func natureHasEffect(pd *pb.PetData) bool {
	if pd == nil || pd.GetNature() == 0 {
		return false
	}
	attr := pd.GetAttributeInfo()
	if attr == nil {
		return false
	}
	n := 0
	for _, st := range []*pb.PetAttributeData{
		attr.GetHp(), attr.GetAttack(), attr.GetSpecialAttack(),
		attr.GetDefense(), attr.GetSpecialDefense(), attr.GetSpeed(),
	} {
		if st != nil && (st.GetTotalRace() != 0 || st.GetTalent() != 0 || st.GetBaseValue() != 0) {
			n++
		}
	}
	return n == 6
}

// battleEnterPet 用 battle_cfg 的真宠物 conf/base 拼一只合成 Pet:
// 种类/头像/属性取真宠物,等级/性别/身高/体重/声音/性格取龙棋士(逐字段与最终捕捉一致),
// 异色由护盾倍率预判(shiny),用于异色头像与标记;血脉/炫彩/污染等其余字段清掉——
// 它们在 enter 阶段还不是最终宠物的值。
func (p *Pipeline) battleEnterPet(enemy *pb.PetData, petConf uint32, shiny bool) *pet.Pet {
	pd, ok := proto.Clone(enemy).(*pb.PetData)
	if !ok {
		pd = &pb.PetData{}
	}
	conf := petConf
	pd.ConfId = &conf
	if base, _, ok := p.db.PetBaseOf(petConf); ok && base != 0 {
		b := base
		pd.BaseConfId = &b
	}
	pd.Name = nil // 龙棋士的名字不是最终宠物的
	// 性格保留:龙棋士战斗里的 nature 就是最终宠物的性格(实测一致);普通对战在别处清掉。
	pd.BloodId = nil
	pd.MutationType = nil
	if shiny {
		mutation := uint32(1) // MDT_SHINING
		pd.MutationType = &mutation
	}
	pd.GlassInfo = nil
	pd.TalentRank = nil
	pd.SpecialityId = nil
	pd.WearMedalConfId = nil
	return pet.ToPet(pd, p.db)
}
