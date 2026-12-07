package main

import (
	"database/sql"
	"encoding/hex"
	"fmt"
	"time"

	_ "modernc.org/sqlite"
)

func main() {
	db, _ := sql.Open("sqlite", "/tmp/snap.db")
	defer db.Close()
	rows, _ := db.Query("SELECT conn_id, key, updated_at FROM sessions WHERE length(key)>0 ORDER BY updated_at DESC")
	defer rows.Close()
	for rows.Next() {
		var cid string
		var key []byte
		var ts int64
		rows.Scan(&cid, &key, &ts)
		fmt.Printf("%s|%s|%.1fh\n", cid, hex.EncodeToString(key), time.Since(time.Unix(ts, 0)).Hours())
	}
}
