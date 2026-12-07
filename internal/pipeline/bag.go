package pipeline

import (
	"time"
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

// bagSweep 累积一轮分页背包全量,末页对账(与 petSweep/eggSweep 同构)。
//
// 为什么必须这样做:背包超过一页时(实测 1237 件 = 1000 + 237 两页),
// 若每页都对账,page1 会把 page2 的 237 件当失效删掉,page2 又反过来删 page1 的
// 1000 件 —— 237/1000 来回横跳,Web 背包页数量抖动,还让客户端以为数据异常重拉全量
// (2026-12-06 被服务器「请求过于频繁」踢下线的伴生现象)。
//
// 只有 page 1..total 连续到达才在末页对账;乱序/漏页本轮失效,避免误删。
type bagSweep struct {
	gids     map[int64]bool
	nextPage uint32
	valid    bool
	start    time.Time
}

// handleBag 处理背包分页回包。
func (p *Pipeline) handleBag(m capture.Message, acc string) bool {

	if m.Opcode != scene.OpBagItemInfoByPageRsp {
		return false
	}
	types, page, total, pageNum := scene.ParseBagInfo(m.AppBody)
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
	// 分页累积:每页只 upsert,末页才据完整快照对账。
	as := p.acct(acc)
	sw := as.bagSweep
	if page <= 1 || sw == nil { // 新一轮:从第 1 页起累积
		sw = &bagSweep{gids: map[int64]bool{}, nextPage: 1, valid: page <= 1, start: m.Time}
		as.bagSweep = sw
	}
	if page != sw.nextPage { // 乱序/漏页:本轮不对账,避免误删
		sw.valid = false
	}
	sw.nextPage = page + 1
	for _, it := range items {
		sw.gids[it.GID] = true
	}
	// total=0(proto3 省略)时,按「本页不满 page_num」判断末页。
	// page_num 实测 1000;为 0(老包无此字段)则退化为按 1000。
	if total == 0 {
		if pageNum == 0 {
			pageNum = 1000
		}
		if uint32(len(items)) < pageNum {
			total = page // 本页不满,就是末页
		} else {
			return true // 满页且不知道总页数,等下一页
		}
	}
	if page < total {
		return true
	}
	// 末页:据完整快照清除库中已不存在(用光/卖掉/入孵)的物品。
	gids := make([]int64, 0, len(sw.gids))
	for g := range sw.gids {
		gids = append(gids, g)
	}
	if sw.valid {
		if n, err := sc.PruneMissingBagItems(gids); err == nil && n > 0 {
			log.Printf("用户 %s 背包对账: 清理 %d 条已失效物品", acc, n)
		}
	}
	as.bagSweep = nil
	log.Printf("用户 %s 背包同步完成: %d 件物品(已解析名称)", acc, len(gids))
	return true
}
