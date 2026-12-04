package pipeline

import (
	"encoding/base64"
	"log"

	"github.com/whoisnian/rocom-capture/internal/scene"
	"github.com/whoisnian/rocom-capture/internal/store"
	"github.com/whoisnian/rocom-parse/capture"
)

// 背包(二开新增)。
//
// 0x1344 ZONE_GET_BAG_ITEM_INFO_BY_PAGE_RSP 全量下发整包背包(分页时逐页来,
// 但实测 total_page=1 一次给全)。收到就把该账号背包整表替换。
// 物品中文名/图标走 BAG_ITEM_CONF(gamedata),大类名走 BAG_ITEM_TYPE_CONF。

// handleBag 处理背包分页回包。
func (p *Pipeline) handleBag(m capture.Message, acc string) bool {
	if m.Opcode != scene.OpBagItemInfoByPageRsp {
		return false
	}
	types := scene.ParseBagInfo(m.AppBody)
	if len(types) == 0 {
		return true
	}
	var items []store.BagItem
	for _, tl := range types {
		typeName := p.db.BagTypeName(tl.Type)
		for _, e := range tl.Items {
			it := store.BagItem{
				GID:         int64(e.GID),
				ItemID:      int64(e.ItemID),
				Num:         int64(e.Num),
				Type:        int(tl.Type),
				TypeName:    typeName,
				Level:       int64(e.Level),
				Stage:       int64(e.Stage),
				UpdateTime:  int64(e.UpdateTime),
				ExpireTime:  int64(e.ExpireTime),
				CanInBattle: e.CanInBattle,
				Flags:       int64(e.Flags),
			}
			if info, ok := p.db.BagItem(e.ItemID); ok {
				it.Name = info.Name
				it.Icon = info.Icon
			}
			if len(e.EggData) > 0 {
				it.Extra = base64.StdEncoding.EncodeToString(e.EggData)
			}
			items = append(items, it)
		}
	}
	if err := p.st.For(acc).SetBagItems(items); err != nil {
		log.Printf("背包落库失败: %v", err)
		return true
	}
	log.Printf("用户 %s 背包同步完成: %d 件物品(已解析名称)", acc, len(items))
	return true
}
