package scene

import "google.golang.org/protobuf/encoding/protowire"

// 同世界在线玩家与同游捕捉 —— 二开新增(2026-12-07)。
//
// 结论(实测): 在好友世界里同行时, 服务器会把这些下发到你(访客侧):
//
//   1. 对方玩家的完整实体(ActorInfo.avatar 12) —— 名字/等级/坐标/朝向/丢出的精灵/捕捉状态
//   2. 在线访客变更通知(0x02e3 OnlineVisitorChangeNotify)
//   3. 访客信息同步(0x039d PlayerVisitInfoSyncNotify)
//   4. 同游捕捉(TogetherCatchInfo) —— related_name / catched_name / is_onwer_catch
//
// 也就是说**好友抓到什么、在哪、是否牵手, 你这边全都收得到**,
// 不需要"观战", 因为客户端要为对方画角色与捕捉动画。

const (
	// OpOnlineVisitorChangeNotify = 0x02e3, s2c: 在线访客变更(谁进来/谁走了)
	OpOnlineVisitorChangeNotify = 0x02e3
	// OpPlayerVisitInfoSyncNotify = 0x039d, s2c: 访客信息同步
	OpPlayerVisitInfoSyncNotify = 0x039d
	// OpRelationInteractNotify = 0x159d, s2c: 牵手/互动状态变化
	OpRelationInteractNotify = 0x159d
)

// Visitor 是同一世界里的一个在线玩家。
type Visitor struct {
	Uin      uint64
	Name     string
	Level    int32
	IsOwner  bool // 是否为该世界的主人
	AvatarID uint64
}

// TogetherCatch 是一次同游捕捉(对方或自己抓到)。
type TogetherCatch struct {
	IsTogether   bool   // 是否同游一起抓的
	IsOwnerCatch bool   // 是否「我」抓到的
	RelatedUin   uint64 // 相关玩家(同行者)
	RelatedName  string
	CatchedUin   uint64 // 实际抓到的人的 uin
	CatchedName  string
	CatchTime    int64
	TransferDeadline int64
}

// ParseOnlineVisitors 从 0x02e3 / 0x039d 里抽在线玩家列表。
//
// 两个消息的具体嵌套结构未逐字段标定, 这里做通用扫描:
// 找「名字(bytes) + 相邻 uin(varint)」的成对出现, 覆盖常见布局。
func ParseOnlineVisitors(body []byte) []Visitor {
	var out []Visitor
	seen := map[uint64]bool{}
	var walkFn func(b []byte, depth int)
	walkFn = func(b []byte, depth int) {
		if depth <= 0 {
			return
		}
		var pendingUin uint64
		var pendingName string
		var pendingLv int32
		scanFields(b, func(num protowire.Number, typ protowire.Type, v []byte, gv uint64) {
			switch typ {
			case protowire.VarintType:
				// uin 量级大(数十亿), 等级量级小(<200), 据此粗分
				if gv > 1000000 {
					pendingUin = gv
				} else if gv > 0 && gv < 200 {
					pendingLv = int32(gv)
				}
			case protowire.BytesType:
				if n := utf8Name(v); n != "" {
					pendingName = n
				} else {
					walkFn(v, depth-1)
				}
			}
		})
		if pendingUin != 0 && pendingName != "" && !seen[pendingUin] {
			seen[pendingUin] = true
			out = append(out, Visitor{Uin: pendingUin, Name: pendingName, Level: pendingLv})
		}
	}
	walkFn(body, 3)
	return out
}

// ParseTogetherCatch 从含 TogetherCatchInfo 的消息里抽同游捕捉。
//
// TogetherCatchInfo(10) 字段:
//   1 is_catch_together(bool)  2 is_onwer_catch(bool)
//   3 related_uin(varint)      4 related_name(string)
//   5 catch_time(varint)       6 transfer_deadline(varint)
//   7 catched_uin(varint)      8 catched_name(string)
func ParseTogetherCatch(body []byte) []TogetherCatch {
	var out []TogetherCatch
	var walkFn func(b []byte, depth int)
	walkFn = func(b []byte, depth int) {
		if depth <= 0 {
			return
		}
		scanFields(b, func(num protowire.Number, typ protowire.Type, v []byte, gv uint64) {
			if typ != protowire.BytesType {
				return
			}
			// 试当 TogetherCatchInfo 解
			var tc TogetherCatch
			var hasCatch bool
			var ru, cu uint64
			var rn, cn string
			scanFields(v, func(n protowire.Number, t protowire.Type, vv []byte, gg uint64) {
				switch int(n) {
				case 1:
					tc.IsTogether = gg != 0
					hasCatch = true
				case 2:
					tc.IsOwnerCatch = gg != 0
				case 3:
					ru = gg
				case 4:
					rn = string(vv)
				case 5:
					tc.CatchTime = int64(gg)
				case 6:
					tc.TransferDeadline = int64(gg)
				case 7:
					cu = gg
				case 8:
					cn = string(vv)
				}
			})
			// 判定: 有 catched_name 或 related_name 才算真的 TogetherCatchInfo
			if hasCatch && (cn != "" || rn != "") {
				tc.RelatedUin, tc.RelatedName = ru, rn
				tc.CatchedUin, tc.CatchedName = cu, cn
				out = append(out, tc)
				return
			}
			walkFn(v, depth-1)
		})
	}
	walkFn(body, 3)
	return out
}

// utf8Name 判断 bytes 是否像中文/字母名字(可打印且长度 2..24)。
func utf8Name(b []byte) string {
	if len(b) < 2 || len(b) > 72 {
		return ""
	}
	for _, c := range b {
		if c < 0x20 || c == 0x7f {
			return ""
		}
	}
	return string(b)
}
