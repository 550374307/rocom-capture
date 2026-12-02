package store

import (
	"encoding/json"
	"time"
)

// 背包物品(二开新增)。
//
// 数据源:0x1344 ZONE_GET_BAG_ITEM_INFO_BY_PAGE_RSP 的 bag_info.item_list[]:
//   type(物品大类枚举) + items[](BagItem:gid/id/num/level/stage/update_time/...)
// 每次收到都是全量快照,故整表替换。item_id 对应 BAG_ITEM_CONF.id(名称/图标由 gamedata 补)。

// BagItem 是背包里一件物品。
type BagItem struct {
	GID        int64  `json:"gid"`
	ItemID     int64  `json:"itemId"`
	Num        int64  `json:"num"`
	Type       int    `json:"type"`     // BagItemType 枚举值
	TypeName   string `json:"typeName"` // 大类中文名(材料/蛋/球…)
	Name       string `json:"name"`     // 物品名(BAG_ITEM_CONF)
	Icon       string `json:"icon,omitempty"`
	Level      int64  `json:"level,omitempty"`
	Stage      int64  `json:"stage,omitempty"`
	UpdateTime int64  `json:"updateTime,omitempty"`
	ExpireTime int64  `json:"expireTime,omitempty"`
	CanInBattle bool  `json:"canInBattle,omitempty"`
	Flags      int64  `json:"flags,omitempty"`
	Extra      string `json:"extra,omitempty"` // 蛋数据/勋章等附加信息的 JSON
}

// SetBagItems 整表替换某账号的背包。
func (sc *Scoped) SetBagItems(items []BagItem) error {
	tx, err := sc.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`DELETE FROM bag_item WHERE account=?`, sc.account); err != nil {
		return err
	}
	now := time.Now().Unix()
	stmt, err := tx.Prepare(`INSERT INTO bag_item(
account,gid,item_id,num,type,type_name,name,icon,level,stage,
update_time,expire_time,can_in_battle,flags,extra,updated_at)
VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`)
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
