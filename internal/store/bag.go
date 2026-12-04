package store

import (
	"encoding/json"
	"strings"
	"time"
)

// 背包物品(二开新增)。
//
// 数据源:0x1344 ZONE_GET_BAG_ITEM_INFO_BY_PAGE_RSP 的 bag_info.item_list[]:
//   type(物品大类枚举) + items[](BagItem:gid/id/num/level/stage/update_time/...)
// 每次收到都是全量快照,故整表替换。item_id 对应 BAG_ITEM_CONF.id(名称/图标由 gamedata 补)。

// BagItem 是背包里一件物品。
type BagItem struct {
	GID         int64  `json:"gid"`
	ItemID      int64  `json:"itemId"`
	Num         int64  `json:"num"`
	Type        int    `json:"type"`     // BagItemType 枚举值
	TypeName    string `json:"typeName"` // 大类中文名(材料/蛋/球…)
	Name        string `json:"name"`     // 物品名(BAG_ITEM_CONF)
	Icon        string `json:"icon,omitempty"`
	Level       int64  `json:"level,omitempty"`
	Stage       int64  `json:"stage,omitempty"`
	UpdateTime  int64  `json:"updateTime,omitempty"`
	ExpireTime  int64  `json:"expireTime,omitempty"`
	CanInBattle bool   `json:"canInBattle,omitempty"`
	Flags       int64  `json:"flags,omitempty"`
	Extra       string `json:"extra,omitempty"` // 蛋数据/勋章等附加信息的 JSON
}

// SetBagItems 写入某账号的背包物品(累积合并,不删旧)。
//
// 服务器按大类分页下发(每帧 bag_info.item_list 只含当页的分类),同一账号一次
// 完整同步可能触发多帧;早期实现每帧整表替换,后到的部分页会把先前页冲掉,
// 表现为「背包里只剩最后几类」。故改为按 gid upsert:多帧、多页、重登都自然合并。
func (sc *Scoped) SetBagItems(items []BagItem) error {
	if len(items) == 0 {
		return nil
	}
	tx, err := sc.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	now := time.Now().Unix()
	stmt, err := tx.Prepare(`INSERT INTO bag_item(
account,gid,item_id,num,type,type_name,name,icon,level,stage,
update_time,expire_time,can_in_battle,flags,extra,updated_at)
VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)
ON CONFLICT(account,gid) DO UPDATE SET item_id=excluded.item_id,num=excluded.num,
type=excluded.type,type_name=excluded.type_name,name=excluded.name,icon=excluded.icon,
level=excluded.level,stage=excluded.stage,update_time=excluded.update_time,
expire_time=excluded.expire_time,can_in_battle=excluded.can_in_battle,
flags=excluded.flags,extra=excluded.extra,updated_at=excluded.updated_at`)
	if err != nil {
		return err
	}
	defer stmt.Close()
	for _, it := range items {
		if _, err := stmt.Exec(sc.account, it.GID, it.ItemID, it.Num, it.Type, it.TypeName,
			it.Name, it.Icon, it.Level, it.Stage, it.UpdateTime, it.ExpireTime,
			b2i(it.CanInBattle), it.Flags, it.Extra, now); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// PruneMissingBagItems 删除服务端已不再下发的背包行（物品用光/卖掉）。
//
// SetBagItems 是纯 upsert（多帧多页重登要合并），从不删旧 ——
// 于是用光的物品永久留在表里，而 LoadProgress 与 wiki 进度都靠这张表判「背包里还有」，
// 结果早已采过的点仍显示为可采。
// 对账时机：收到整份背包快照（gid 集合完整）之后调用，传本次快照里出现的全部 gid。
func (sc *Scoped) PruneMissingBagItems(keepGIDs []int64) (int64, error) {
	if len(keepGIDs) == 0 {
		return 0, nil // 空集合不删，避免误清空
	}
	ph := make([]string, len(keepGIDs))
	args := make([]any, 0, len(keepGIDs)+1)
	args = append(args, sc.account)
	for i, g := range keepGIDs {
		ph[i] = "?"
		args = append(args, g)
	}
	res, err := sc.db.Exec(
		`DELETE FROM bag_item WHERE account=? AND gid NOT IN (`+strings.Join(ph, ",")+`)`, args...)
	if err != nil {
		return 0, err
	}
	n, _ := res.RowsAffected()
	return n, nil
}

// BagItems 返回某账号的全部背包物品(按类型、物品 id 排序)。
func (sc *Scoped) BagItems() ([]BagItem, error) {
	rows, err := sc.rdb.Query(`SELECT gid,item_id,num,type,type_name,name,icon,level,stage,
update_time,expire_time,can_in_battle,flags,extra
FROM bag_item WHERE account=? ORDER BY type,item_id,gid`, sc.account)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []BagItem
	for rows.Next() {
		var it BagItem
		var canBattle int
		if err := rows.Scan(&it.GID, &it.ItemID, &it.Num, &it.Type, &it.TypeName, &it.Name,
			&it.Icon, &it.Level, &it.Stage, &it.UpdateTime, &it.ExpireTime,
			&canBattle, &it.Flags, &it.Extra); err != nil {
			return nil, err
		}
		it.CanInBattle = canBattle != 0
		out = append(out, it)
	}
	return out, rows.Err()
}

var _ = json.Marshal

// EggBrief 是背包里某 item_id 的蛋关联信息(供背包页联动「精灵蛋」Tab)。
type EggBrief struct {
	ItemID   int64  `json:"itemId"`
	Count    int    `json:"count"`
	Species  string `json:"species,omitempty"`
	Hatching bool   `json:"hatching"`
	Shiny    bool   `json:"shiny"`
	Colorful bool   `json:"colorful"`
	TypeName string `json:"typeName,omitempty"`
	Family   string `json:"family,omitempty"`
}

// EggsByItemID 按 item_id 汇总本账号的蛋,供背包页把蛋关联到「精灵蛋」Tab。
//
// 关联键就是 item_id(背包物品的 item_id 与 eggs 表的 item_id 同源)。
// shiny/colorful 从 eggs.data 的 JSON 里读(shiny / colorful 两个布尔字段,
// 由 pet.EggView 序列化时写入);typeName 是品类名(异色精灵蛋 / 炫彩精灵蛋)。
func (sc *Scoped) EggsByItemID() (map[int64]*EggBrief, error) {
	rows, err := sc.rdb.Query(`SELECT item_id, species, hatching, data FROM eggs WHERE account=?`, sc.account)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64]*EggBrief{}
	for rows.Next() {
		var itemID int64
		var species, data string
		var hatching int
		if err := rows.Scan(&itemID, &species, &hatching, &data); err != nil {
			return nil, err
		}
		b := out[itemID]
		if b == nil {
			b = &EggBrief{ItemID: itemID}
			out[itemID] = b
		}
		b.Count++
		if b.Species == "" {
			b.Species = species
		}
		if hatching != 0 {
			b.Hatching = true
		}
		var v struct {
			Shiny    bool   `json:"shiny"`
			Colorful bool   `json:"colorful"`
			TypeName string `json:"typeName"`
			Parents  any    `json:"parents"`
		}
		if data != "" && json.Unmarshal([]byte(data), &v) == nil {
			if v.Shiny {
				b.Shiny = true
			}
			if v.Colorful {
				b.Colorful = true
			}
			if b.TypeName == "" {
				b.TypeName = v.TypeName
			}
		}
	}
	return out, rows.Err()
}
