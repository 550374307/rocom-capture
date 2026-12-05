package gamedata

// 静态采集点索引(二开新增)。
//
// wiki_poi.json 的 wt_gather 点位有 3932 个(卡洛西亚大陆), 坐标固定。
// 这里按场景预建一份切片并缓存, 供 pipeline 的 gather 状态推断快速取用。
//
// 为什么单独索引而不是遍历 db.pois: db.pois 混了 7000+ 其他类点位,
// 而 gather 扫描在角色每次移动后都要跑一遍, 全量遍历太浪费。

import (
	_ "embed"
	"encoding/json"
	"log"
	"strings"
	"sync"
)

// GatherStatic 是一个静态采集点(世界坐标, 厘米)。
type GatherStatic struct {
	X, Y int32
	Z    int32
	Name string
}

var (
	gatherStaticOnce  sync.Once
	gatherStaticCache map[uint32][]GatherStatic
)

// GatherStaticPoints 返回某场景的静态采集点列表(只读, 共享)。
func (db *DB) GatherStaticPoints(sceneRes uint32) []GatherStatic {
	gatherStaticOnce.Do(func() {
		gatherStaticCache = map[uint32][]GatherStatic{}
		for res, list := range db.pois {
			out := make([]GatherStatic, 0, 64)
			for _, p := range list {
				if p.K == "wt_gather" {
					out = append(out, GatherStatic{X: p.X, Y: p.Y, Z: p.Z, Name: p.N})
				}
			}
			if len(out) > 0 {
				gatherStaticCache[res] = out
			}
		}
	})
	return gatherStaticCache[sceneRes]
}

//go:embed data/gather_icons.json
var gatherIconsRaw []byte

// GatherIcon 是某种采集物的图标索引(gather_icons.json)。
type GatherIcon struct {
	File string `json:"file"`
	W    int    `json:"w"`
	H    int    `json:"h"`
}

var (
	gatherIconOnce sync.Once
	gatherIconMap  map[string]GatherIcon
)

// GatherIconFor 返回某采集物名称对应的图标; ok=false 表示没有专属图标。
func GatherIconFor(name string) (GatherIcon, bool) {
	gatherIconOnce.Do(func() {
		gatherIconMap = map[string]GatherIcon{}
		if len(gatherIconsRaw) == 0 {
			return
		}
		if err := json.Unmarshal(gatherIconsRaw, &gatherIconMap); err != nil {
			log.Printf("采集物图标索引解析失败: %v", err)
		}
	})
	// 先精确匹配, 再按后缀模糊匹配: wiki 的名字带大小前缀(「中型黑晶琉璃」「小型黄石榴石」),
	// 而配置里的 icon 是不带前缀的(「黑晶琉璃」), 直接用会对不上。
	if v, ok := gatherIconMap[name]; ok {
		return v, true
	}
	for k, v := range gatherIconMap {
		if k == name || strings.HasSuffix(name, k) || strings.Contains(name, k) {
			return v, true
		}
	}
	return GatherIcon{}, false
}

// GatherIconPath 返回前端可直接引用的图标相对路径(worldmap 组)。
func GatherIconPath(name string) string {
	if ic, ok := GatherIconFor(name); ok {
		return "worldmap/" + ic.File + ".webp"
	}
	return ""
}
