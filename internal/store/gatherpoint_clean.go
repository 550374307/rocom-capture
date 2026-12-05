package store

// DeleteGatherPointsWhere 按条件删除采集点(一次性清洗用)。
//
// where 由调用方给出, 只用于内部管理端点, 不接受外部输入拼接。
func (s *Store) DeleteGatherPointsWhere(where string) (int64, error) {
	res, err := s.db.Exec(`DELETE FROM gather_point WHERE ` + where)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}
