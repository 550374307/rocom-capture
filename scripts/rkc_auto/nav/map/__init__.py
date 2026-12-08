"""地图操作与传送 —— 2026-12-09 由 rkcctl 归档并入。

## 来自哪里

本包 12 个文件原先在分叉仓库 bingyang1/rkc-ctl 的 rkcctl/ 目录，
2026-12-09 判定为「223 主线空白且独特价值」，整体搬入。

归档副本: /opt/merge/rkc-ctl-archive/rkcctl/
判定文档: docs/RKCCTL_VERDICT.md

## 模块职责

传送核心:
  teleport_v4     单次传送标准流程（模板匹配 20 档穷举求 S/uc/vc）
  map_ops         地图操作方法类（摇杆/触摸/缩放/平移）

坐标换算:
  map_calib       地图坐标换算标定
  map_transform   从截图反解缩放倍率与视口位置
  point_register  点集配准（全量 POI uv + 图标像素 -> uc,vc,S）

图标定位:
  iconname        图标名字匹配，直点真实像素
  iconloc         预测位置附近搜图标，校正点击坐标

缩放控制:
  zoomtouch       触摸拖动滑块（实测最可靠）
  zoomctl         缩放控制 + 点集配准验证
  slider          缩放条滑块检测 v3（兼容昼夜）

可视区:
  visdetect       自动检测地图可视区
  mapdetect       地图判据 v3

## 关键设计（teleport_v4 的改进）

旧版传送流程都要先「缩到最小」，而连按 RT 缩到最小在**大世界误执行会丢精灵**。
v4 改为模板匹配 + 20 档穷举投票，与当前缩放档位无关，直接得 S/uc/vc，
消除了这个危险环节。

## 依赖

PIL (pillow) / cv2 (opencv) / numpy / scipy
坐标换算与模板匹配需要图像处理库。
"""