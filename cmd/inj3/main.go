package main

import (
	"database/sql"
	"encoding/hex"
	"flag"
	"fmt"
	"strings"
	"time"

	_ "modernc.org/sqlite"
)

const ddl = `CREATE TABLE IF NOT EXISTS sessions (conn_id TEXT PRIMARY KEY, account TEXT, key BLOB, updated_at INTEGER);`

func main() {
	// 网关侧地址(如 192.168.5.222);从命令行给,避免把内网地址写死。
	gw := flag.String("gw", "", "网关侧 host")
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

	dst, _ := sql.Open("sqlite", "/tmp/inj2.db")
	defer dst.Close()
	dst.Exec(ddl)

	for _, r := range rs {
		k, _ := hex.DecodeString(r.hk)
		parts := strings.SplitN(r.cid, "|", 2)
		if len(parts) != 2 {
			fmt.Println("跳过(格式异常):", r.cid)
			continue
		}
		srv := parts[0]
		cli := parts[1]
		// 端口 = 最后一个冒号之后
		ci := strings.LastIndex(cli, ":")
		if ci < 0 {
			fmt.Println("跳过(无端口):", r.cid)
			continue
		}
		port := cli[ci+1:]
		gwCid := srv + "|" + *gw + ":" + port
		fmt.Printf("原 %s\n  端口=%s 网关视角=%s\n", r.cid, port, gwCid)
		for _, cid := range []string{r.cid, gwCid} {
			_, e := dst.Exec(`INSERT INTO sessions(conn_id,key,account,updated_at) VALUES(?,?,?,?)
				ON CONFLICT(conn_id) DO UPDATE SET key=excluded.key,account=excluded.account,updated_at=excluded.updated_at`,
				cid, k, "UID:436266821", time.Now().Unix())
			if e != nil {
				fmt.Printf("  FAIL %s: %v\n", cid, e)
			} else {
				fmt.Printf("  OK   %-46s %.1fh前\n", cid, time.Since(time.Unix(r.ts, 0)).Hours())
			}
		}
	}
	var n int
	dst.QueryRow("SELECT COUNT(*) FROM sessions").Scan(&n)
	fmt.Println("inj2.db 行数:", n)
}
