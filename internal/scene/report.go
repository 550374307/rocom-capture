package scene

// 回顾(精灵报告)协议解析。
//
// 入口: 魔力之源与噜噜对话选「回顾」。
// 链路(2026-12-06 实测抓包):
//   0x0139 NPC_DIALOG_SELECT_REQ  c2s  选对话选项
//   0x0252 GET_PET_REPORT_INFOS_BY_PAGE_REQ  c2s  f1=页码(0 起)
//   0x0253 GET_PET_REPORT_INFOS_BY_PAGE_RSP  s2c  f4=每只精灵的 PetReportInfo
//   0x0254 FINISH_PET_REPORT_REQ  c2s  完成回顾(领洛克贝)
//   0x0255 FINISH_PET_REPORT_RSP  s2c  f2=submit_pet_reward(获得的洛克贝总数)
//
// PetReportInfo 字段(protoc --decode_raw 校验 all.pb):
//   pet_brief(1) report_infos(2,repeated) final_ratio(3) base_coin(4) total_coin(5)
//
// 回顾价值 = total_coin = base_coin × final_ratio ÷ 10000。
// final_ratio = ∏(每条 report.ratio) ÷ 10000^(n-1) —— 522 只样本 100% 验证。
//
// 倍率构成(REPORT_COIN_RATIO_CONF 23 条, 由服务器合成):
//   天赋(rcr=1): 一般般1× 还不错2× 相当好3× 了不起5×
//   勋章(rcr=2): 12 种奖牌各 2×
//   异色(rcr=3): 5×
//   玻璃(rcr=4/5): 1.5×
//   血脉(rcr=6): 奇异 5×
// base_coin 由 PET_REPORT_SCORE_CONF 评分表(point×品质系数)驱动, 服务器算好直接下发。

import (
	"google.golang.org/protobuf/encoding/protowire"

	"github.com/whoisnian/rocom-capture/internal/wire"
)

const (
	OpGetPetReportReq    = 0x0252 // ZONE_GET_PET_REPORT_INFOS_BY_PAGE_REQ
	OpGetPetReportRsp    = 0x0253 // ZONE_GET_PET_REPORT_INFOS_BY_PAGE_RSP
	OpFinishPetReportReq = 0x0254 // ZONE_FINISH_PET_REPORT_REQ
	OpFinishPetReportRsp = 0x0255 // ZONE_FINISH_PET_REPORT_RSP
)

// PetReportInfo 是一只精灵的回顾报告。
type PetReportInfo struct {
	Gid       uint32       `json:"gid"`        // 精灵实例 id
	ConfID    uint32       `json:"confId"`     // 精灵种类 id
	Reports   []ReportItem `json:"reports"`    // 报告条目(倍率构成)
	Ratio     uint32       `json:"ratio"`      // final_ratio(1/10000 单位)
	BaseCoin  uint32       `json:"baseCoin"`   // 基础洛克贝
	TotalCoin uint32       `json:"totalCoin"`  // 回顾价值(洛克贝)
}

// ReportItem 是报告里的一条(天赋/勋章/异色/血脉等)。
type ReportItem struct {
	ID    uint32 `json:"id"`    // REPORT_COIN_RATIO_CONF 的 id
	Rcr   uint32 `json:"rcr"`   // ReportCoinRatio 枚举
	Param uint32 `json:"param"` // 参数(天赋档位/奖牌 id)
	Ratio uint32 `json:"ratio"` // 本条倍率(1/10000 单位)
}

func vOr(b []byte, want protowire.Number) uint32 {
	if v, ok := wire.Varint(b, want); ok {
		return uint32(v)
	}
	return 0
}

// ParsePetReportRsp 解析 0x0253 的全部精灵报告。
func ParsePetReportRsp(body []byte) []PetReportInfo {
	var out []PetReportInfo
	for _, sub := range wire.Subs(body, 4) {
		pi := PetReportInfo{}
		if b := wire.SubMsg(sub, 1); b != nil { // pet_brief
			pi.Gid = vOr(b, 1)
			pi.ConfID = vOr(b, 2)
		}
		for _, rb := range wire.Subs(sub, 2) { // report_infos
			pi.Reports = append(pi.Reports, ReportItem{
				ID:    vOr(rb, 1),
				Rcr:   vOr(rb, 2),
				Param: vOr(rb, 3),
				Ratio: vOr(rb, 4),
			})
		}
		pi.Ratio = vOr(sub, 3)
		pi.BaseCoin = vOr(sub, 4)
		pi.TotalCoin = vOr(sub, 5)
		if pi.Gid != 0 {
			out = append(out, pi)
		}
	}
	return out
}

// ParseFinishPetReportRsp 解析 0x0255 的回顾完成奖励(洛克贝总数)。
func ParseFinishPetReportRsp(body []byte) uint32 {
	return vOr(body, 2) // submit_pet_reward
}
