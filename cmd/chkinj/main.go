package main

import (
	"database/sql"
	"fmt"
	"time"

	_ "modernc.org/sqlite"
)

func main() {
	db, _ := sql.Open("sqlite", "/tmp/inj.db")
	defer db.Close()
	var n int
	db.QueryRow("SELECT COUNT(*) FROM sessions").Scan(&n)
	fmt.Println("inj.db sessions rows:", n)
	rows, _ := db.Query("SELECT conn_id, length(key), updated_at FROM sessions")
	if rows != nil {
		defer rows.Close()
		for rows.Next() {
			var cid string
			var kl int
			var ts int64
			rows.Scan(&cid, &kl, &ts)
			fmt.Printf("  %-46s key=%-3d age=%.1fh\n", cid, kl, time.Since(time.Unix(ts, 0)).Hours())
		}
	}
}
