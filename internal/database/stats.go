package database

import (
	"database/sql"
	"fmt"
	"time"
)

type Stats struct {
	Inbounds   int
	Clients    int
	Online     int
	TrafficUp  int64
	TrafficDown int64
	Host       string
	Version    string
}

func GetStats(db *sql.DB, host, version string) (*Stats, error) {
	s := &Stats{Host: host, Version: version}

	// Inbounds
	db.QueryRow("SELECT COUNT(*) FROM xray_inbounds WHERE enable = 1").Scan(&s.Inbounds)

	// Clients
	db.QueryRow("SELECT COUNT(*) FROM xray_client_stats").Scan(&s.Clients)

	// Online (таблица может отсутствовать в старых версиях)
	db.QueryRow("SELECT COUNT(*) FROM xray_online_clients").Scan(&s.Online)

	// Traffic
	var up, down sql.NullInt64
	db.QueryRow("SELECT COALESCE(SUM(up),0), COALESCE(SUM(down),0) FROM xray_inbounds").Scan(&up, &down)
	if up.Valid { s.TrafficUp = up.Int64 }
	if down.Valid { s.TrafficDown = down.Int64 }

	return s, nil
}

func GetExpiringSoon(db *sql.DB, days int) ([]string, error) {
	deadline := time.Now().AddDate(0, 0, days).UnixMilli()
	rows, err := db.Query("SELECT email FROM xray_client_stats WHERE expiry_time > 0 AND expiry_time < ? ORDER BY expiry_time", deadline)
	if err != nil { return nil, err }
	defer rows.Close()
	var emails []string
	for rows.Next() {
		var e string
		if rows.Scan(&e) == nil { emails = append(emails, e) }
	}
	return emails, nil
}

func GetTopTraffic(db *sql.DB, limit int) ([]map[string]interface{}, error) {
	rows, err := db.Query("SELECT email, up, down FROM xray_client_stats ORDER BY (up+down) DESC LIMIT ?", limit)
	if err != nil { return nil, err }
	defer rows.Close()
	var out []map[string]interface{}
	for rows.Next() {
		var e string; var up, down int64
		if rows.Scan(&e, &up, &down) == nil {
			out = append(out, map[string]interface{}{"email": e, "up": up, "down": down})
		}
	}
	return out, nil
}

func ResetAllTraffic(db *sql.DB) error {
	_, err := db.Exec("UPDATE xray_client_stats SET up=0, down=0")
	if err != nil { return err }
	_, err = db.Exec("UPDATE xray_inbounds SET up=0, down=0")
	return err
}

func BackupDB(dbPath, backupDir string) (string, error) {
	name := fmt.Sprintf("%s/x-ui-backup-%s.db", backupDir, time.Now().Format("2006-01-02_15-04-05"))
	// Копирование через sqlite3 или io — см. handlers
	return name, nil
}

type ClientInfo struct {
	Email      string
	Enable     bool
	ExpiryTime int64
	TotalGB    int64
	Up         int64
	Down       int64
	Inbound    string
	LastOnline string
}

func GetClientByEmail(db *sql.DB, email string) (*ClientInfo, error) {
	query := `
		SELECT c.email, c.enable, c.expiry_time, c.total_gb, c.up, c.down, 
			   i.remark as inbound_name
		FROM xray_client_stats c
		LEFT JOIN xray_inbounds i ON c.inbound_id = i.id
		WHERE c.email = ?
	`
	var c ClientInfo
	err := db.QueryRow(query, email).Scan(&c.Email, &c.Enable, &c.ExpiryTime, 
		&c.TotalGB, &c.Up, &c.Down, &c.Inbound)
	if err != nil {
		return nil, err
	}
	return &c, nil
}

func SearchClientsByEmail(db *sql.DB, query string) ([]ClientInfo, error) {
	sql := `
		SELECT c.email, c.enable, c.expiry_time, c.total_gb, c.up, c.down, i.remark
		FROM xray_client_stats c
		LEFT JOIN xray_inbounds i ON c.inbound_id = i.id
		WHERE c.email LIKE ?
		ORDER BY c.email
		LIMIT 20
	`
	rows, err := db.Query(sql, "%"+query+"%")
	if err != nil { return nil, err }
	defer rows.Close()
	
	var clients []ClientInfo
	for rows.Next() {
		var c ClientInfo
		if err := rows.Scan(&c.Email, &c.Enable, &c.ExpiryTime, 
			&c.TotalGB, &c.Up, &c.Down, &c.Inbound); err == nil {
			clients = append(clients, c)
		}
	}
	return clients, nil
}

func UpdateClientExpiry(db *sql.DB, email string, expiryMs int64) error {
	_, err := db.Exec("UPDATE xray_client_stats SET expiry_time = ? WHERE email = ?", 
		expiryMs, email)
	return err
}

func ResetClientTraffic(db *sql.DB, email string) error {
	_, err := db.Exec("UPDATE xray_client_stats SET up=0, down=0 WHERE email = ?", email)
	return err
}
