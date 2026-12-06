"""统一入口 —— 按子命令调用各功能模块。

各子命令彼此独立, 不共享功能约束。

用法:
  python -m rkc_auto.cli catch --count 3
  python -m rkc_auto.cli catch --species 咕噜球 --count 1
  python -m rkc_auto.cli route --file route.json
  python -m rkc_auto.cli status
"""

import argparse, json, sys, time

from . import common
from .common import position, player_state, wilds


def cmd_status(args):
    acc = common.account()
    print("账号:", acc)
    p = position()
    print("位置: (%s, %s, %s)  camYaw=%s  真实朝向=%s" % (
        p.get("x"), p.get("y"), p.get("z"), p.get("camYaw"),
        common.real_heading(p.get("camYaw") or 0)))
    st = player_state()
    print("状态: 战斗=%s 游泳=%s 攀爬=%s 乘骑=%s ui=%s" % (
        st.get("inBattle"), st.get("swimming"), st.get("climbing"),
        st.get("riding"), st.get("uiState")))
    sb = p.get("selectedBall")
    kind = p.get("selectedBallKind")
    kindname = {1: "球", 2: "精灵/其它"}.get(kind, "未知")
    print("当前投掷槽: %s (conf=%s kind=%s %s)" % (
        kindname, sb if sb else "-", kind, p.get("selectedBallCount") or ""))
    ws = wilds()
    print("可见野怪: %d" % len(ws))
    for w in ws[:10]:
        print("   %-10s lv=%-4s age=%sms" % (w.get("species"), w.get("lv"), w.get("ageMs")))


def cmd_catch(args):
    from .catch_ball import capture
    from .run_route import move as M

    def closer(tx, ty, stop):
        return M.walk_to(tx, ty, stop_dist=stop, log=print)

    caught = 0
    tries = 0
    while caught < args.count and tries < args.count * 4:
        tries += 1
        st = player_state()
        if st.get("inBattle"):
            print("战斗中, 退出...")
            from .common import flee as F
            F.flee()
            continue
        if st.get("swimming"):
            print("游泳中, 等待上岸...")
            time.sleep(5)
            continue
        r = capture.capture_once(species=args.species, closer=closer, log=print)
        if r.get("caught"):
            caught += 1
            print("  OK 捕获 %s (累计 %d)" % (r.get("target"), caught))
        else:
            print("  未捕获: %s" % r.get("reason"))
        time.sleep(0.8)
    print("完成: 尝试 %d 捕获 %d" % (tries, caught))


def cmd_route(args):
    from .run_route import route
    nodes = json.load(open(args.file, encoding="utf-8"))
    route.run_route(nodes, log=print)


def cmd_teleport(args):
    from .teleport import nodes as N
    p = position()
    x, y = p.get("x") or 0, p.get("y") or 0
    n = N.nearby(x, y, radius_m=args.radius, node_type=args.type)
    if not n:
        print("附近(%.0fm)无可用传送点" % args.radius)
        return
    print("最近传送点: cfg=%s npc=%s (%s,%s) 类型=%s 距离=%.0fm" % (
        n.get("cfgId"), n.get("npcId"), n.get("x"), n.get("y"),
        N.node_type(n.get("cfgId")), math.hypot((n.get("x") or 0) - x, (n.get("y") or 0) - y) / 100.0))


def cmd_mine(args):
    from .mining import spots as S
    from .mining import scheduler as SCH
    p = position()
    near = (p.get("x") or 0, p.get("y") or 0)
    picked = S.pick_slots(count=args.slots, near=near, radius_m=args.radius)
    print("附近采集点(可采 %d 个):" % len(picked))
    for pt, dm in picked:
        print("   %-10s (%.0fm) u=%.3f v=%.3f" % (
            pt.get("name"), dm, pt.get("u") or 0, pt.get("v") or 0))
    sch = SCH.Scheduler(team_size=5)
    print("空闲编队序号(未投掷时全空):", sch.idle_members())


def main(argv=None):
    import math
    ap = argparse.ArgumentParser(prog="rkc_auto")
    sub = ap.add_subparsers(dest="cmd", required=True)

    sp = sub.add_parser("status", help="查看当前状态")
    sp.set_defaults(func=cmd_status)

    sp = sub.add_parser("catch", help="自动丢球捕捉")
    sp.add_argument("--count", type=int, default=1)
    sp.add_argument("--species", default=None)
    sp.set_defaults(func=cmd_catch)

    sp = sub.add_parser("route", help="按路线跑图")
    sp.add_argument("--file", required=True, help="路线 JSON: [{x,y,name}]")
    sp.set_defaults(func=cmd_route)

    sp = sub.add_parser("teleport", help="查询可用传送点")
    sp.add_argument("--radius", type=float, default=3000.0, help="搜索半径(米)")
    sp.add_argument("--type", default=None, help="magic_source/cauldron/guardian")
    sp.set_defaults(func=cmd_teleport)

    sp = sub.add_parser("mine", help="查询可采集点与编队调度")
    sp.add_argument("--slots", type=int, default=5)
    sp.add_argument("--radius", type=float, default=3000.0, help="搜索半径(米)")
    sp.set_defaults(func=cmd_mine)

    args = ap.parse_args(argv)
    return args.func(args)


if __name__ == "__main__":
    sys.exit(main() or 0)