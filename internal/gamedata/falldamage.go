package gamedata

// 落体伤害模型(2026-12-09 实测校准)。
//
// ## 数据来源
//
// 用户受控实验 + dump 回溯 8 个样本(每个事件回溯 15 秒找最高点):
//
//   时间        扣血  最高z   落差      摔死
//   00:44:17     6    7627    47.6m    是
//   00:45:01     6    7105    48.6m    是
//   01:14:54     4    5991    42.3m    否
//   01:15:19     6    6391    47.8m    是
//   01:16:26     1    3079    17.3m    否
//   01:17:09     1    4943    34.9m    否
//   01:17:35     6    6166    48.5m    是
//   01:18:37     6    7276    55.0m    是
//
// 用户补充的受控观测:
//   「6300 左右下落, 到 1350 处直接摔死」   -> 落差 49.5m -> 摔死
//   「3050 左右下落, 扣一血(共6血)」        -> 落差 17.0m -> 扣 1
//   「50m 左右应该是摔死的阈值」             -> 与数据吻合
//
// ## 模型
//
//   落差 < 15m      不扣血
//   15m ~ 17m       扣 1(开始扣血的阈值)
//   17m ~ 42m       线性 1 -> 4
//   42m ~ 47m       线性 4 -> 6
//   >= 47m          扣满 6 = 摔死
//
// **注意 34.9m 那次只扣 1 血**, 与线性模型不符。
// 可能是采样丢包导致「最高 z」没采到真实值(实际落差更小)。
// 这个模型取的是**保守上界**(宁可高估伤害), 后续有更多样本再校准。

// 落体伤害阈值(厘米)。
const (
	// FallSafeCm 以内不扣血(实测 9.7m / 9.9m 都没扣)。
	FallSafeCm = 1500
	// FallHurtCm 开始扣血(用户实测 3050->1350 = 1700cm 扣 1)。
	FallHurtCm = 1700
	// FallFlatCm 之后伤害增长变缓(42.3m 扣 4 是最接近的实测点)。
	FallFlatCm = 4230
	// FallDeathCm 摔死阈值(用户说约 50m, 实测 47.6m 已摔死)。
	FallDeathCm = 4700
)

// FallDamage 按落差估算扣血点数(满血 6 点)。
//
// dropCm 是下落高度(正数)。返回 0~6。
func FallDamage(dropCm float64) int {
	if dropCm < float64(FallSafeCm) {
		return 0
	}
	if dropCm >= float64(FallDeathCm) {
		return 6
	}
	if dropCm <= float64(FallHurtCm) {
		return 1
	}
	if dropCm <= float64(FallFlatCm) {
		// 1700 -> 1, 4230 -> 4
		ratio := (dropCm - float64(FallHurtCm)) / float64(FallFlatCm-FallHurtCm)
		return 1 + int(ratio*3+0.5)
	}
	// 4230 -> 4, 4700 -> 6
	ratio := (dropCm - float64(FallFlatCm)) / float64(FallDeathCm-FallFlatCm)
	return 4 + int(ratio*2+0.5)
}

// FallDamageLabel 给人类读的伤害描述。
func FallDamageLabel(dropCm float64) string {
	d := FallDamage(dropCm)
	switch {
	case d == 0:
		return "安全"
	case d >= 6:
		return "摔死"
	}
	return "扣血"
}