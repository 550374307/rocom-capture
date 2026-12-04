package store

// 账号进度查询（二开）。
//
// 这些都是已有表的只读查询，用来判断地图上的点位「这个账号有没有做过」：
//   bag_item          背包物品 -> 采集物「已有」
//   pets              已捕捉精灵 -> 精灵生态「已捕获」
//   battle_log        战斗记录 -> 对战NPC「已战斗」（数量级判断）
//   star_state        眠枭之星 -> 「已收集」
//   flower_seed       稀兽花种 -> 「已使用」
//   worldmap_explore  区域探索 -> 解锁度

// ProgressData 是一个账号的进度快照。
type ProgressData struct {
	Items    []string           `json:"items"`
	Pets     []string           `json:"pets"`
	Stars    []int64            `json:"stars"`
	Seeds    []int64            `json:"seeds"`
	Explore  map[int64][2]int32 `json:"explore,omitempty"`
	Battles  int                `json:"battles"`
	Accounts []string           `json:"-"`
}

// LoadProgress 读取某账号的进度集合。
func (s *Store) LoadProgress(account string) (*ProgressData, error) {
	out := &ProgressData{Explore: map[int64][2]int32{}}

	// 背包物品名
	rows, err := s.rdb.Query(`SELECT DISTINCT name FROM bag_item WHERE account=? AND name<>'' AND num>0`, account)
	if err == nil {
		for rows.Next() {
			var n string
			if rows.Scan(&n) == nil && n != "" {
				out.Items = append(out.Items, n)
			}
		}
		rows.Close()
	}

	// 已捕捉物种
	rows, err = s.rdb.Query(`SELECT DISTINCT species FROM pets WHERE account=? AND species<>''`, account)
	if err == nil {
		for rows.Next() {
			var n string
			if rows.Scan(&n) == nil && n != "" {
				out.Pets = append(out.Pets, n)
			}
		}
		rows.Close()
	}

	// 眠枭之星
	rows, err = s.rdb.Query(`SELECT refresh_id FROM star_state WHERE account=? AND state>0`, account)
	if err == nil {
		for rows.Next() {
			var id int64
			if rows.Scan(&id) == nil {
				out.Stars = append(out.Stars, id)
			}
		}
		rows.Close()
	}

	// 稀兽花种
	rows, err = s.rdb.Query(`SELECT cfg_id FROM flower_seed WHERE account=?`, account)
	if err == nil {
		for rows.Next() {
			var id int64
			if rows.Scan(&id) == nil {
				out.Seeds = append(out.Seeds, id)
			}
		}
		rows.Close()
	}

	// 探索进度
	rows, err = s.rdb.Query(`SELECT npc_id, got, total FROM worldmap_explore WHERE account=?`, account)
	if err == nil {
		for rows.Next() {
			var id int64
			var got, total int32
			if rows.Scan(&id, &got, &total) == nil {
				out.Explore[id] = [2]int32{got, total}
			}
		}
		rows.Close()
	}

	// 战斗次数
	_ = s.rdb.QueryRow(`SELECT COUNT(*) FROM battle_log WHERE account=?`, account).Scan(&out.Battles)

	return out, nil
}

// HasBagItem 判断背包里是否有某物品（用于采集物「已采集」判定）。
func (s *Store) HasBagItem(account, name string) bool {
	var n int
	_ = s.rdb.QueryRow(`SELECT COUNT(*) FROM bag_item WHERE account=? AND name=?`, account, name).Scan(&n)
	return n > 0
}

// HasPet 判断是否捕捉过某精灵。
func (s *Store) HasPet(account, name string) bool {
	var n int
	_ = s.rdb.QueryRow(`SELECT COUNT(*) FROM pets WHERE account=? AND (species=? OR name=?)`, account, name, name).Scan(&n)
	return n > 0
}
