package scene

import (
	"google.golang.org/protobuf/encoding/protowire"

	"github.com/whoisnian/rocom-capture/internal/wire"
)

// 背包解析(二开新增)。
//
//	0x1344 ZONE_GET_BAG_ITEM_INFO_BY_PAGE_RSP:
//	  ret_info(1) total_page(2) req_page(3)
//	  bag_info(4): gid(1) item_list(3, repeated BagItemTypeList) ...
//	    BagItemTypeList: type(1,枚举) items(2, repeated BagItem) sort_type(3) total_num(4)
//	      BagItem: gid(1) id(2) num(3) update_time(4) expire_time(5) can_charge(6)
//	               remain_use_cnt(7) max_use_cnt(8) effect_value(9) can_in_battle(10)
//	               bag_item_flags(11) level(12) stage(13) type(14) egg_data(15) ...
//
// 只取展示需要的字段;egg_data 等附加块整段 base64 留给前端/离线分析。
const OpBagItemInfoByPageRsp = 0x1344

// BagItemType 是一个物品大类及其物品。
type BagItemType struct {
	Type  int32
	Items []BagItemEntry
}

// BagItemEntry 是背包里一件物品的精简投影。
type BagItemEntry struct {
	GID         uint32
	ItemID      uint32
	Num         uint64
	UpdateTime  uint32
	ExpireTime  uint32
	Level       uint32
	Stage       uint32
	Type        uint32
	CanInBattle bool
	Flags       uint32
	EggData     []byte // 15:PetEggBrief,原样保留
}

// ParseBagInfo 解 0x1344 的 AppBody,返回按大类分组的物品、当前页号、总页数。
//
// 字段号来自 all.pb 描述符(protoc --decode_raw 校验):
//   ret_info(1) total_page(2) req_page(3) bag_info(4) page_num(5) version(6) no_new_data(7)
// total_page=0 时 proto3 省略该字段,此时按「末页特征」判断(见 pipeline.bagSweep)。
func ParseBagInfo(body []byte) (types []BagItemType, page, total, pageNum uint32) {
	if v, ok := wire.Varint(body, 3); ok { // req_page
		page = uint32(v)
	}
	if v, ok := wire.Varint(body, 2); ok { // total_page
		total = uint32(v)
	}
	if v, ok := wire.Varint(body, 5); ok { // page_num(每页上限,实测 1000)
		pageNum = uint32(v)
	}
	bag := subMsg(body, 4)
	if bag == nil {
		return nil, page, total, pageNum
	}
	var out []BagItemType
	for _, tl := range wire.Subs(bag, 3) {
		var cur BagItemType
		if v, ok := wire.Varint(tl, 1); ok {
			cur.Type = int32(v)
		}
		for _, item := range wire.Subs(tl, 2) {
			var e BagItemEntry
			wire.ScanFields(item, func(num protowire.Number, typ protowire.Type, val []byte, v uint64) {
				if typ == protowire.BytesType {
					if num == 15 {
						e.EggData = append([]byte(nil), val...)
					}
					return
				}
				switch num {
				case 1:
					e.GID = uint32(v)
				case 2:
					e.ItemID = uint32(v)
				case 3:
					e.Num = v
				case 4:
					e.UpdateTime = uint32(v)
				case 5:
					e.ExpireTime = uint32(v)
				case 10:
					e.CanInBattle = v != 0
				case 11:
					e.Flags = uint32(v)
				case 12:
					e.Level = uint32(v)
				case 13:
					e.Stage = uint32(v)
				case 14:
					e.Type = uint32(v)
				}
			})
			if e.ItemID != 0 {
				cur.Items = append(cur.Items, e)
			}
		}
		if len(cur.Items) > 0 {
			out = append(out, cur)
		}
	}
	return out, page, total, pageNum
}
