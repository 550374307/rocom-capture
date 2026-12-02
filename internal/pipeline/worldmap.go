package pipeline

import (
	"log"

	"github.com/whoisnian/rocom-capture/internal/store"
	"github.com/whoisnian/rocom-parse/capture"
	"google.golang.org/protobuf/encoding/protowire"
)

// 地名详情(精灵踪迹/露天对战/眠枭之星收集进度)解析 —— 二开新增。
//
// 数据来源(客户端 BigMapModuleData/SceneModule Lua 逆向 + 实测抓包确认):
// 传送通知 0x015c 的 self_info(21) → avatar(12) → world_map_info(19)
//   → layered_world_map_explore_info(4) → explore_infos(1, repeated)
//   每条 {npc_id(1), belong_camp(2), explore_num(3), total_num(4)}
// 这就是大地图上点地名弹出的「精灵踪迹 7/8 / 露天对战 1/1 / 眠枭之星 4/7」的原始数据:
// 客户端本地按 belong_camp 聚合到地名、按 npc_id 归类到统计类型
// (WORLD_EXPLORING_STATISTIC_CONF: 1=眠枭之星 2=露天对战 3=智慧树苗 4=精灵踪迹)。
//
// 只在传送时下发(进场景首次走 0x0151/0152 没有这份数据),故挂在 onTeleport 里。

type exploreRow struct {
	NPCID uint32
	Camp  uint32
	Got   int32
	Total int32
}

// bytesAt 取字段 num 的第一个 bytes 载荷;找不到返回 nil。
func bytesAt(b []byte, num protowire.Number) []byte {
	var out []byte
	eachBytes(b, num, func(v []byte) {
		if out == nil {
			out = v
		}
	})
	return out
}

// eachBytes 遍历字段 num 的所有 bytes 载荷(字段可能是单个或 repeated)。
func eachBytes(b []byte, num protowire.Number, fn func([]byte)) {
	for len(b) > 0 {
		fn2, typ, n := protowire.ConsumeTag(b)
		if n < 0 {
			return
		}
		b = b[n:]
		if fn2 == num && typ == protowire.BytesType {
			v, m := protowire.ConsumeBytes(b)
			if m < 0 {
				return
			}
			b = b[m:]
			fn(v)
			continue
		}
		m := protowire.ConsumeFieldValue(fn2, typ, b)
		if m < 0 {
			return
		}
		b = b[m:]
	}
}

// eachVarint 遍历一条消息里的所有 varint 字段。
func eachVarint(b []byte, fn func(num protowire.Number, v uint64)) {
	for len(b) > 0 {
		fn2, typ, n := protowire.ConsumeTag(b)
		if n < 0 {
			return
		}
		b = b[n:]
		if typ == protowire.VarintType {
			v, m := protowire.ConsumeVarint(b)
			if m < 0 {
				return
			}
			b = b[m:]
			fn(fn2, v)
			continue
		}
		m := protowire.ConsumeFieldValue(fn2, typ, b)
		if m < 0 {
			return
		}
		b = b[m:]
	}
}

// parseWorldMapExplore 用 wire 级扫描取 explore_infos。
func parseWorldMapExplore(body []byte) []exploreRow {
	self := bytesAt(body, 21)
	if self == nil {
		return nil
	}
	avatar := bytesAt(self, 12)
	if avatar == nil {
		return nil
	}
	wm := bytesAt(avatar, 19)
	if wm == nil {
		return nil
	}
	layered := bytesAt(wm, 4)
	if layered == nil {
		return nil
	}
	var out []exploreRow
	eachBytes(layered, 1, func(one []byte) {
		var r exploreRow
		eachVarint(one, func(num protowire.Number, v uint64) {
			switch num {
			case 1:
				r.NPCID = uint32(v)
			case 2:
				r.Camp = uint32(v)
			case 3:
				r.Got = int32(v)
			case 4:
				r.Total = int32(v)
			}
		})
		if r.NPCID != 0 || r.Camp != 0 {
			out = append(out, r)
		}
	})
	return out
}

// recordWorldMapExplore 落库探索进度(在 onTeleport 时调用)。
func (p *Pipeline) recordWorldMapExplore(acc string, m capture.Message) {
	rows := parseWorldMapExplore(m.AppBody)
	if len(rows) == 0 {
		return
	}
	items := make([]store.WorldMapExploreRow, 0, len(rows))
	for _, r := range rows {
		items = append(items, store.WorldMapExploreRow{
			NPCID: r.NPCID, Camp: r.Camp, Got: r.Got, Total: r.Total,
		})
	}
	if err := p.st.SetWorldMapExplore(acc, items); err != nil {
		log.Printf("探索进度落库失败: %v", err)
	}
}

// ParseWorldMapExploreForTest 暴露解析函数供离线验证。
func ParseWorldMapExploreForTest(body []byte) []exploreRow {
	return parseWorldMapExplore(body)
}
