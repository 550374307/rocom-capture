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
// 但实测 total_page=1 一次给全)。
//
// 落库分两步：先 SetBagItems 按 gid upsert（多帧多页重登要能合并），
// 再 PruneMissingBagItems 按本次快照的 gid 全集删掉旧行。
//
// 早前只做了第一步、没做第二步，注释还写着「整表替换」——实际是纯合并，
// 于是用光/卖掉的物品、以及**入孵后不再占背包格的蛋**都永久留在表里。
// 实测后果：背包页「精灵蛋」分类 432 条，而蛋页/游戏内真实只有 402 颗背包蛋
// +9 颗在孵；其中 9 条是孵蛋器残留、27 条是历史脏数据。
//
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
	sc := p.st.For(acc)
	if err := sc.SetBagItems(items); err != nil {
		log.Printf("背包落库失败: %v", err)
		return true
	}
	// 对账：本次快照就是整包背包，gid 不在其中的行说明物品已用光/卖掉/
	// 进了孵蛋器（入孵后不占背包格），必须删掉，否则「背包里还有」的判断
	// 会一直为真（采集进度、蛋数量都靠它）。
	gids := make([]int64, 0, len(items))
	for _, it := range items {
		gids = append(gids, it.GID)
	}
	if n, err := sc.PruneMissingBagItems(gids); err == nil && n > 0 {
		log.Printf("用户 %s 背包对账: 清理 %d 条已失效物品", acc, n)
	}
	log.Printf("用户 %s 背包同步完成: %d 件物品(已解析名称)", acc, len(items))
	return true
}
