package pipeline

// 投掷(丢球)统计的采集(二开新增)。
//
// 每收到一发 0x0200 BEGIN_THROW_REQ 就落一行 throw_log；
// 紧接着的 0x0201 BEGIN_THROW_RSP 带 ret_code，按 throw_id 回填。
//
// 实测(2026-12-06, Pal 骑乘静止连丢 51 发):
//   throw_id 从 544 单调递增、连续无缺号 = 每发都成功
//   item_conf_id 恒为 100274(调温球)
//   没实际捕获时不会出现 0x0206 PROCESS_THROW_REQ

import (
	"log"
	"strconv"
	"time"

	"github.com/whoisnian/rocom-capture/internal/pet"
	"github.com/whoisnian/rocom-capture/internal/scene"
	"github.com/whoisnian/rocom-capture/internal/store"
	"github.com/whoisnian/rocom-parse/capture"
)

// handleThrow 处理投掷相关 opcode。返回 true 表示已消费该消息。
func (p *Pipeline) handleThrow(m capture.Message, acc string) bool {
	switch m.Opcode {
	case scene.OpBeginThrowReq:
		req, ok := scene.ParseBeginThrowReq(m.AppBody)
		if !ok {
			return true // 解析不出 item_conf_id 就忽略，不污染统计
		}
		sc := p.st.For(acc)
		name := ""
		// 丢精灵时 item_conf_id=0(协议里球种字段为空), 此时 gid 是那只精灵的实例 id。
		// 用 gid 查宠物表拿名字, 否则前端只能显示「ID 0」。
		if req.ItemConfID == 0 && req.Gid > 0 {
			if pe, perr := sc.GetPet(uint32(req.Gid)); perr == nil && pe != nil {
				name = "精灵:" + pe.Species
			} else {
				name = "精灵 gid=" + strconv.Itoa(int(req.Gid))
			}
		} else if info, found := p.db.BagItem(uint32(req.ItemConfID)); found {
			name = info.Name
		}
		rec := &store.ThrowLog{
			Account: acc, ThrowID: req.ThrowID, ItemConfID: req.ItemConfID,
			ItemName: name, Gid: req.Gid, ThrowType: req.ThrowType,
			PetTeamIdx: -1, PetTeamPos: -1,
			RetCode: -1, Ok: false,
			AtMs: m.Time.UnixMilli(),
		}
		// 丢精灵时补上它在编队里的位置(数据来自 pet_team 表,
		// 由 ParseTeams 在登录/换队时刷入, 无需额外抓包)。
		if req.ItemConfID == 0 && req.Gid > 0 {
			if loc := sc.TeamLocFor(uint32(req.Gid)); loc != nil {
				rec.PetTeamIdx = loc.TeamIdx
				rec.PetTeamPos = loc.Pos
			}
		}
		if rec.AtMs == 0 {
			rec.AtMs = time.Now().UnixMilli()
		}
		if err := sc.AppendThrow(rec); err != nil {
			log.Printf("投掷落库失败: %v", err)
		} else {
			// 前端角色页据此刷新
			p.srv.Hub().Broadcast("throw", acc, map[string]any{
				"throwId": req.ThrowID, "itemConfId": req.ItemConfID,
				"itemName": name, "gapMs": rec.GapMs, "atMs": rec.AtMs,
			})
		}
		return true

	case scene.OpProcessThrowReq:
		// 0x0206: 球命中精灵时才有。带目标坐标/配置 id/背刺标志,
		// 按 throw_id 回填到 0x0200 那行, 不新插行(同一发球的两个阶段)。
		req, ok := scene.ParseProcessThrowReq(m.AppBody)
		if !ok || len(req.Targets) == 0 {
			return true
		}
		tg := req.Targets[0] // 一发球只锁一个目标
		info := store.TargetInfo{
			NpcID: tg.NpcID, ConfID: tg.NpcConfID, IsBackStab: tg.IsBackStab,
		}
		if tg.HasPos {
			info.X, info.Y, info.Z = tg.Pos.X, tg.Pos.Y, tg.Pos.Z
		}
		info.Species = p.db.Species(uint32(tg.NpcConfID))
		if _, pb, ok := p.db.PetBaseOf(uint32(tg.NpcConfID)); ok {
			_ = pb // 等级不在 PetBaseInfo 里, 留空由前端显示"—"
		}
		sc := p.st.For(acc)
		if err := sc.SetThrowTarget(req.ThrowID, info); err != nil {
			log.Printf("投掷命中回填失败: %v", err)
		}
		return true

	case scene.OpThrowCatchFinishReq:
		// 0x1982: 捕捉完成。**只记录, 不改 throw_log 的 caught 标志** ——
		// 那条路已由「获得宠物事件」(fillThrowCaughtPet)负责, 两边都写会让
		// 同一次捕捉被算两次(实测 2026-12-06: caughtCount=42 而实际只抓了约 21 只)。
		//
		// 这里保留解析是为了未来需要「捕捉尝试次数」时能拿到 throw_id。
		if cf, ok := scene.ParseCatchFinishReq(m.AppBody); ok {
			log.Printf("[CATCH-FINISH] throw_id=%d npc=%d", cf.ThrowID, cf.NpcID)
		}
		return true

	case scene.OpBeginThrowRsp:
		code, ok := scene.ParseBeginThrowRspRetCode(m.AppBody)
		if !ok {
			return true
		}
		// 响应只带 ret_code 与 throw_id(后者在 field2，实测与请求一致)，
		// 靠它对齐到刚落的行。取不到 throw_id 时就更新最近一行。
		tid, gotID := scene.ParseBeginThrowRspThrowID(m.AppBody)
		sc := p.st.For(acc)
		if gotID {
			if err := sc.SetThrowRetCode(tid, code, code == 0); err != nil {
				log.Printf("投掷响应回填失败: %v", err)
			}
		} else {
			if err := sc.SetThrowRetCodeLatest(code, code == 0); err != nil {
				log.Printf("投掷响应回填(最近行)失败: %v", err)
			}
		}
		return true
	}
	return false
}

// backfillThrowCatch 把一次成功捕捉的目标信息回填到最近一发投掷记录。
//
// 为什么靠「最近一发」而不是 id: throw_catch_notify 里没有 throw_id,
// 只有实体 actor_id。但同一时刻天上只有一发球在飞, 抓包时序上「最近的未捕获发」
// 就是这一发。若该发已被更早的 0x1982 标记过 caught, 这里只补目标信息不重复计数。
func (p *Pipeline) backfillThrowCatch(acc string, npcID uint64, cfgID, lv int32, pos scene.Position) {
	sc := p.st.For(acc)
	info := store.TargetInfo{
		NpcID:   int64(npcID),
		ConfID:  cfgID,
		Level:   lv,
		X:       pos.X,
		Y:       pos.Y,
		Z:       pos.Z,
		Species: p.db.Species(uint32(cfgID)),
	}
	if err := sc.BackfillCaught(info); err != nil {
		log.Printf("捕捉目标回填失败: %v", err)
	}
}

// fillThrowCaughtPet 把一次「获得宠物(捕捉)」回填到最近一发投掷记录。
//
// 为什么用这个而不是 throw_catch_notify: 后者只有实体 actor_id, 没有精灵名;
// 而「获得宠物」事件(0x0243/0x030c/0x132c/0x0160 等通道)带完整 PetData,
// 有 Species、gid、等级、性格, 是「抓到了什么」最权威的来源。
//
// 关联方式: 捕捉成功后服务器才下发新宠物, 且前后会有十几秒空档,
// 取「最近一发未标记 caught 的投掷」即可。若已被 0x1982 标记, 仍补 species。
func (p *Pipeline) fillThrowCaughtPet(acc string, pp *pet.Pet) {
	sc := p.st.For(acc)
	info := store.TargetInfo{
		Species: pp.Species,
		ConfID:  int32(pp.ConfID),
		Level:   int32(pp.Level),
	}
	if err := sc.BackfillCaught(info); err != nil {
		log.Printf("捕捉宠物回填失败: %v", err)
	}
}
