package main

import (
	"database/sql"
	"fmt"
	"time"

	_ "modernc.org/sqlite"
)

func main() {
	db, err := sql.Open("sqlite", "/tmp/snap.db")
	if err != nil {
		panic(err)
	}
	defer db.Close()

	var total int
	var withKey sql.NullInt64
	db.QueryRow("SELECT COUNT(*), SUM(CASE WHEN length(key)>0 THEN 1 ELSE 0 END) FROM sessions").Scan(&total, &withKey)
	var fresh int
	db.QueryRow("SELECT COUNT(*) FROM sessions WHERE length(key)>0 AND updated_at>=?", time.Now().Add(-24*time.Hour).Unix()).Scan(&fresh)
	fmt.Printf("sessions total=%d withKey=%d fresh24h=%d\n", total, withKey.Int64, fresh)

	rows, _ := db.Query("SELECT conn_id, length(key), updated_at, COALESCE(account,'') FROM sessions ORDER BY updated_at DESC LIMIT 15")
	if rows != nil {
		defer rows.Close()
		fmt.Println("=== recent 15 ===")
		for rows.Next() {
			var cid, acct string
			var klen int
			var ts int64
			rows.Scan(&cid, &klen, &ts, &acct)
			age := time.Since(time.Unix(ts, 0)).Hours()
			fmt.Printf("  %-44s key=%-3d %.1fh %s\n", cid, klen, age, acct)
		}
	}
}