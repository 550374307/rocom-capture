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
"os"
	"log"
	"strconv"
	"time"

	"github.com/whoisnian/rocom-capture/internal/pet"
	"github.com/whoisnian/rocom-capture/internal/scene"
	"github.com/whoisnian/rocom-capture/internal/store"
	"github.com/whoisnian/rocom-parse/capture"
)

// handleThrow 处理投掷相关 opcode。返回 true 表示已消费该消息。
var dbgThrow = os.Getenv("ROCOM_DBG_THROW") != ""
func (p *Pipeline) handleThrow(m capture.Message, acc string) bool {
	switch m.Opcode {
	case scene.OpBeginThrowReq:
		if dbgThrow { log.Printf("[THROW-DBG] 收到 0x0200 acc=%s", acc) }
		req, ok := scene.ParseBeginThrowReq(m.AppBody)
		if !ok {
			if dbgThrow { log.Printf("[THROW-DBG] 0x0200 解析失败 acc=%s", acc) }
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
		// 投掷瞬间的相机朝向: 从最近移动包快照取(弹道研究的关键输入)
		if cs := p.conns[m.Session]; cs != nil {
			rec.CamYaw = float64(cs.lastMr.CtrlYaw) / 10
			rec.CamPitch = float64(cs.lastMr.CtrlPitch) / 10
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
			if dbgThrow { log.Printf("[THROW-DBG] 落库成功 id=%d item=%s", req.ThrowID, name) }
			// 前端角色页据此刷新
			p.srv.Hub().Broadcast("throw", acc, map[string]any{
				"throwId": req.ThrowID, "itemConfId": req.ItemConfID,
				"itemName": name, "gapMs": rec.GapMs, "atMs": rec.AtMs,
			})
		}
		return true

	case scene.OpChangeThrowItemReq:
		// 0x0204 CHANGE_SELECTED_THROW_ITEM_REQ: 客户端切换当前选中的投掷物(球种)。
		// 结构: field1{field1=2(类型=球), field2=item_conf_id}, field2=剩余数量。
		// 0x0204 field1.field1 = MainUIModuleEnum.MainUIChooseType:
		// ITEM=0 球 / PET=1 精灵 / MAGIC=2 魔法 (源码 System/MainUI/MainUIModuleEnum.lua)
		ch, ok := scene.ParseChangeThrowItemReq(m.AppBody)
		if !ok {
			return true
		}
		sc := p.st.For(acc)
		confID := sc.BagItemConfID(acc, ch.ItemGID)
		if confID == 0 {
			confID = ch.ItemGID
		}
		_ = sc.SetSelectedBall(acc, confID, ch.Count, m.Time.UnixMilli(), ch.ItemType)
		if dbgThrow {
			log.Printf("[THROW-DBG] 0x0204 切换球种 gid=%d type=%d 剩余=%d", ch.ItemGID, ch.ItemType, ch.Count)
			log.Printf("[THROW-DBG] 0x0204 RAW %x", m.AppBody)
		}
		return true

	case scene.OpProcessThrowReq:
		// 0x0206 PROCESS_THROW_REQ **不属于丢球流程**。
		//
		// 逆向依据(2026-12-06, ThrowLightBallSession.luac):
		//   local TargetNpcInfos = self:CheckRevealNpc(Range)
		//   if not table.isNil(TargetNpcInfos) then
		//     Req.throw_target_npc_infos = TargetNpcInfos
		//     SendWithHandler(ZONE_SCENE_PROCESS_THROW_REQ, ...)
		//
		// 全工程只有「魔法星光球飞行中揭示周围 NPC」这一条路径发它。
		// 实测 161 发普通投掷里 0 次出现 —— 不是「罕见」, 是根本不同一条链路。
		//
		// 普通丢球的命中目标在 0x0202 END_THROW_REQ 里(见下个 case),
		// 之前的实现把命中数据挂在这里, 导致 target_x/y/z 与 is_back_stab 全为空。
		//
		// 保留解析是为了将来做「星光球揭示」功能时能直接复用。
		if req, ok := scene.ParseProcessThrowReq(m.AppBody); ok && len(req.Targets) > 0 {
			log.Printf("[PROCESS-THROW] 星光球揭示 throw_id=%d 目标数=%d", req.ThrowID, len(req.Targets))
		}
		return true

	case scene.OpEndThrowReq:
		// 0x0202 END_THROW_REQ: **普通丢球命中目标的唯一正确来源**。
		//
		// 逆向依据(CatchPetComponent:StartCatchPetInner):
		//   构造 endThrowReq 时填 throw_id / fly_distance / item_conf_id,
		//   再对 AllCatchTargets 逐个填 ThrowTargetNpcInfo(npc_id/npc_conf_id/
		//   is_back_stab/env_type/movement_mode)插入 throw_target_npc_infos,
		//   最后 SendWithHandler(ZONE_SCENE_END_THROW_REQ, ...)。
		//
		// 长度可快速判形态: len=88 空投(无目标), len=136 带 1 个目标。
		req, ok := scene.ParseEndThrowReq(m.AppBody)
		if !ok {
			return true
		}
		sc := p.st.For(acc)
		if len(req.Targets) == 0 {
			// 空投也落 fly_distance 与落点: 球种射程研究靠这些数据,
			// 之前只回填有目标的发, 导致丢空的 fly_distance 全丢(实测 480 发全是 0)。
			_ = sc.SetThrowFly(req.ThrowID, req.FlyDistance,
				int32(req.EndThrowPos[0]), int32(req.EndThrowPos[1]), int32(req.EndThrowPos[2]))
			return true
		}
		tg := req.Targets[0] // 一发球只锁一个主目标
		info := store.TargetInfo{
			NpcID:       int64(tg.NpcID),
			ConfID:      tg.NpcConfID,
			IsBackStab:  tg.IsBackStab,
			FlyDistance: req.FlyDistance,
			EndX:        int32(req.EndThrowPos[0]),
			EndY:        int32(req.EndThrowPos[1]),
			EndZ:        int32(req.EndThrowPos[2]),
		}
		// 落点坐标（field 6）：这是「球停在哪」，与目标自身位置不同。
		// 单位是世界坐标 cm，不除 100 —— 实测与 fly_distance 量级吻合。
		if req.HasPos {
			info.X = int32(req.EndThrowPos[0])
			info.Y = int32(req.EndThrowPos[1])
			info.Z = int32(req.EndThrowPos[2])
		}
		info.Species = p.db.Species(uint32(tg.NpcConfID))
		if err := sc.SetThrowTarget(req.ThrowID, info); err != nil {
			log.Printf("投掷命中回填失败: %v", err)
		} else {
			p.srv.Hub().Broadcast("throw_target", acc, map[string]any{
				"throwId": req.ThrowID, "species": info.Species,
				"confId": tg.NpcConfID, "isBackStab": tg.IsBackStab,
				"flyDistance": req.FlyDistance,
			})
		}
		return true

	case scene.OpThrowCatchFinishReq:
		// 0x1982: 捕捉完成的请求。**带 throw_id**, 与 0x0200 同名发一一对应。
		// 记住它, 0x1983 到达时就能精确定位是哪一发, 不用靠时间邻近猜。
		if cf, ok := scene.ParseCatchFinishReq(m.AppBody); ok {
			p.lastCatchThrowID = cf.ThrowID
			if dbgThrow {
				log.Printf("[THROW-DBG] 0x1982 throw_id=%d", cf.ThrowID)
			}
		}
		return true

	case scene.OpThrowCatchFinishRsp:
		// 0x1983: 捕捉完成响应 —— 真正的捕获成功判定依据。
		//
		// 两种形态(实测):
		//   len=22   只有 f1={f1:0}          -> 撞上了但没抓到, 球碎了
		//   len=86+  多一个 f4(新获得精灵)   -> 真抓到了
		//
		// 精灵配置 id 在 f4.f1.f5(f4.f3 是投掷物 id, 拿去查名字查不到)。
		rsp, ok := scene.ParseCatchFinishRsp(m.AppBody)
		if !ok {
			return true
		}
		sc := p.st.For(acc)
		if rsp.NewGid == 0 {
			// 碎球: 命中精灵但捕获失败, 球破碎消失(未命中的球会回背包, 不算碎)。
			// 用 0x1982 记下的 throw_id 精确标记; 没有 throw_id 才退回时间邻近。
			if p.lastCatchThrowID > 0 {
				if err := sc.MarkThrowBrokenByID(p.lastCatchThrowID); err != nil {
					log.Printf("碎球标记失败: %v", err)
				} else if dbgThrow {
					log.Printf("[THROW-DBG] 碎球 throw_id=%d", p.lastCatchThrowID)
				}
			} else if err := sc.MarkThrowBroken(); err != nil {
				log.Printf("碎球标记失败(无throw_id): %v", err)
			}
			return true
		}
		// 捕获成功: 精灵名用 f4.f1.f5(精灵 conf_id), 不是 f4.f3(投掷物 id)。
		info := store.TargetInfo{
			NpcID:  rsp.TargetEntityID,
			ConfID: rsp.TargetConfID,
			Level:  rsp.NewLevel,
		}
		if rsp.NewPetConfID != 0 {
			info.Species = p.db.Species(uint32(rsp.NewPetConfID))
			info.ConfID = rsp.NewPetConfID
		}
		if p.lastCatchThrowID > 0 {
			if err := sc.MarkThrowCaughtByID(p.lastCatchThrowID, info); err != nil {
				log.Printf("捕捉回填失败: %v", err)
			} else if dbgThrow {
				log.Printf("[THROW-DBG] 捕获成功 throw_id=%d 精灵=%s",
					p.lastCatchThrowID, info.Species)
			}
		} else if err := sc.BackfillCaught(info); err != nil {
			log.Printf("捕捉回填失败: %v", err)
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
