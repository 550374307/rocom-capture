// 从 0x01d8 WORLD_MAP_TELEPORT_RSP 提取 ret_info.ret_code
package scene

import "google.golang.org/protobuf/encoding/protowire"

// ParseWorldMapTeleportRsp 从 s2c ZoneSceneWorldMapTeleportRsp 取 ret_info.ret_code。
// 结构: field 1 = ret_info (submessage), ret_info.field 1 = ret_code
// ret_code == 0 表示成功（字段为 0 时可能省略，取到 ret_info 即默认成功）。
func ParseWorldMapTeleportRsp(body []byte) (retCode int64, ok bool) {
	ri := subMsg(body, 1)
	if ri == nil {
		// 没有 ret_info: 保守视为成功（与既有 retFailed 口径一致）
		return 0, true
	}
	code := int64(0)
	scanFields(ri, func(num protowire.Number, typ protowire.Type, _ []byte, v uint64) {
		if num == 1 && typ == protowire.VarintType {
			code = int64(v)
		}
	})
	return code, code == 0
}
