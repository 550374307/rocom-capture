package main

import (
	"database/sql"
	"encoding/hex"
	"flag"
	"fmt"
	"time"

	_ "modernc.org/sqlite"
)

const ddl = `CREATE TABLE IF NOT EXISTS sessions (
  conn_id TEXT PRIMARY KEY,
  account TEXT,
  key BLOB,
  updated_at INTEGER
);`

func main() {
	// 网关侧地址(如 192.168.5.222);从命令行给,避免把内网地址写死。
	gw := flag.String("gw", "", "网关侧 host")
	flag.Parse()
	_ = gw
	// 1) 读源密钥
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
	fmt.Println("读到密钥条数:", len(rs))

	// 2) 建表(关键: 之前漏了建表, INSERT 静默失败)
	dst, err := sql.Open("sqlite", "/tmp/inj.db")
	if err != nil {
		panic(err)
	}
	defer dst.Close()
	if _, e := dst.Exec(ddl); e != nil {
		panic(e)
	}
	fmt.Println("sessions 表已建")

	// 3) 注入: 同时写原 conn_id 和「网关视角」的 conn_id
	for _, r := range rs {
		k, _ := hex.DecodeString(r.hk)
		// 从原 conn_id 抽出端口: server:port|clientHost:clientPort
		var srv, clip string
		fmt.Sscanf(r.cid, "%[^|]|%s", &srv, &clip)
		// 构造网关视角的 conn_id(客户端 IP 换成 eth0 看到的地址)
		var cliPort string
		if i := len(clip) - 1; i > 0 {
			for j := len(clip) - 1; j >= 0; j-- {
				if clip[j] == ':' {
					cliPort = clip[j+1:]
					break
				}
			}
		}
		gwCid := srv + "|" + *gw + ":" + cliPort
		for _, cid := range []string{r.cid, gwCid} {
			_, e := dst.Exec(`INSERT INTO sessions(conn_id,key,account,updated_at) VALUES(?,?,?,?)
				ON CONFLICT(conn_id) DO UPDATE SET key=excluded.key,account=excluded.account,updated_at=excluded.updated_at`,
				cid, k, "UID:436266821", time.Now().Unix())
			if e != nil {
				fmt.Printf("  注入失败 %s: %v\n", cid, e)
			} else {
				fmt.Printf("  注入成功 %s (key %d 字节, %.1fh前)\n", cid, len(k), time.Since(time.Unix(r.ts, 0)).Hours())
			}
		}
	}

	// 4) 验证
	var n int
	dst.QueryRow("SELECT COUNT(*) FROM sessions").Scan(&n)
	fmt.Println("inj.db sessions 行数:", n)
}
