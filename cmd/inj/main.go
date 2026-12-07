package main

import (
	"database/sql"
	"encoding/hex"
	"flag"
	"fmt"
	"time"

	_ "modernc.org/sqlite"
)

func main() {
	// 网关侧 conn_id 前缀(如 192.168.5.222);从命令行给,避免把内网地址写死在代码里。
	gw := flag.String("gw", "", "网关侧连接地址(host:port 的 host 部分)")
	flag.Parse()
	_ = gw
	src, _ := sql.Open("sqlite", "/tmp/snap.db")
	rows, _ := src.Query("SELECT conn_id, hex(key), updated_at FROM sessions WHERE length(key)>0 ORDER BY updated_at DESC")
	type rec struct{ cid, hk string; ts int64 }
	var rs []rec
	for rows.Next() {
		var r rec
		rows.Scan(&r.cid, &r.hk, &r.ts)
		rs = append(rs, r)
	}
	rows.Close()
	src.Close()

	dst, _ := sql.Open("sqlite", "/tmp/inj.db")
	defer dst.Close()
	for _, r := range rs {
		fmt.Printf("src conn_id: %s (%.1fh)\n", r.cid, time.Since(time.Unix(r.ts, 0)).Hours())
		// 把 tailscale 客户端 IP 换成 eth0 看到的网关地址, 其余照抄
		k, _ := hex.DecodeString(r.hk)
		variants := []string{r.cid}
		if *gw != "" {
			for _, port := range []string{"12105", "11457"} {
				variants = append(variants, "36.155.229.158:8195|"+*gw+":"+port)
			}
		}
		for _, cid := range variants {
			dst.Exec("INSERT INTO sessions(conn_id,key,account,updated_at) VALUES(?,?,?,?) ON CONFLICT(conn_id) DO UPDATE SET key=excluded.key,account=excluded.account,updated_at=excluded.updated_at",
				cid, k, "UID:436266821", time.Now().Unix())
			fmt.Println("  injected:", cid)
		}
	}
	fmt.Println("done")
}
