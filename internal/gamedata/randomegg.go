package gamedata

// RandomEggCandidate 是随机蛋(神奇的蛋)可能的孵出物种。
type RandomEggCandidate struct {
	Conf      uint32 `json:"conf"`
	Name      string `json:"name"`
	HatchSecs int32  `json:"hatchSecs"`
	// SizeHit 表示蛋的身高体重是否落在该行区间内。
	// 仅作参考: 实测这一维不可靠(随机蛋成体尺寸多半破壳才滚), 见 docs/eggs.md。
	SizeHit bool `json:"sizeHit"`
}

// RandomEggCandidates 反推随机蛋(conf_id=0)的候选物种。
//
// 方法(实测依据见 docs/eggs.md):
//   - 随机蛋没有 conf_id, 查不到 PET_EGG_CONF 行, 客户端自己也不知道孵出谁;
//   - 但它的 max_hatched_secs 只能来自 PET_EGG_CONF[隐藏 conf_id].hatch_data,
//     所以「孵化时长相等」是**有实测支撑**的第一维(唯一一例破壳的随机蛋
//     gid 2985 时长 57600 孵出权杖-Ⅱ, 正落在该维筛出的 3 个候选里);
//   - 身高/体重区间作为第二维标注 SizeHit, 但**不据此剔除**(同一例里蛋百分位
//     25% 而成体百分位 80%, 说明随机蛋的尺寸不是按物种滚的)。
//
// 候选可能很多(1138 行里同孵蛋时长的一大批), 因此按「尺寸也命中」优先 + conf 升序。
func (db *DB) RandomEggCandidates(maxHatchSecs int32, heightRaw, weightRaw int32) []RandomEggCandidate {
	if maxHatchSecs <= 0 {
		return nil
	}
	var out []RandomEggCandidate
	for conf, c := range db.eggConf {
		if c.HatchSecs != maxHatchSecs {
			continue
		}
		hit := true
		if c.HeightLow != 0 || c.HeightHigh != 0 {
			if heightRaw < c.HeightLow || heightRaw > c.HeightHigh {
				hit = false
			}
		}
		if c.WeightLow != 0 || c.WeightHigh != 0 {
			if weightRaw < c.WeightLow || weightRaw > c.WeightHigh {
				hit = false
			}
		}
		out = append(out, RandomEggCandidate{
			Conf: conf, Name: c.Name, HatchSecs: c.HatchSecs, SizeHit: hit,
		})
	}
	// 按名字去重: PET_EGG_CONF 里同一物种会有多行(不同形态/皮肤),
	// 对「孵出谁」而言它们是同一个答案, 保留 conf 最小的那行。
	seen := map[string]bool{}
	dedup := out[:0]
	for _, c := range out {
		if c.Name == "" {
			continue
		}
		if seen[c.Name] {
			continue
		}
		seen[c.Name] = true
		dedup = append(dedup, c)
	}
	out = dedup

	// 尺寸命中的排前面, 同组按 conf 升序
	for i := 1; i < len(out); i++ {
		for j := i; j > 0; j-- {
			aa, bb := out[j], out[j-1]
			swap := false
			if aa.SizeHit != bb.SizeHit {
				swap = aa.SizeHit
			} else if aa.Conf < bb.Conf {
				swap = true
			}
			if !swap {
				break
			}
			out[j], out[j-1] = out[j-1], out[j]
		}
	}
	return out
}

// RandomEggPoolSize 返回蛋配置表规模(供前端提示候选池大小)。
func (db *DB) RandomEggPoolSize() int { return len(db.eggConf) }
