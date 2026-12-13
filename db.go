package main

import (
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	_ "github.com/ncruces/go-sqlite3/driver"
	_ "github.com/ncruces/go-sqlite3/vfs/adiantum"
	"golang.org/x/crypto/argon2"
)

const (
	dbFile   = "session.db"
	saltFile = "session.salt"
)

func saltExists() bool {
	_, err := os.Stat(saltFile)
	return err == nil
}

// Genera la clave que se usa para cifrar la base de datos.
func deriveKey(pw string, create bool) (string, error) {
	salt, err := os.ReadFile(saltFile)
	if err != nil {
		if !create {
			return "", fmt.Errorf(T("missing_file"), saltFile)
		}
		salt = make([]byte, 16)
		if _, err := rand.Read(salt); err != nil {
			return "", err
		}
		if err := os.WriteFile(saltFile, salt, 0o600); err != nil {
			return "", err
		}
	}
	key := argon2.IDKey([]byte(pw), salt, 3, 64*1024, 4, 32)
	return hex.EncodeToString(key), nil
}

func openDB(hexKey string) (*sql.DB, error) {
	dsn := fmt.Sprintf("file:%s?vfs=adiantum&_pragma=hexkey(%s)&_pragma=foreign_keys(1)&_pragma=busy_timeout(10000)", dbFile, hexKey)
	db, err := sql.Open("sqlite3", dsn)
	if err != nil {
		return nil, err
	}
	var n int
	if err := db.QueryRow("SELECT count(*) FROM sqlite_master").Scan(&n); err != nil {
		db.Close()
		msg := strings.ToLower(err.Error())

		if strings.Contains(msg, "not a database") || strings.Contains(msg, "malformed") || strings.Contains(msg, "corrupt") {
			return nil, errors.New(T("wrong_pw"))
		}

		return nil, fmt.Errorf(T("db_error"), err)
	}
	return db, nil
}

func dbFiles() []string {
	return []string{dbFile, dbFile + "-journal", dbFile + "-wal", dbFile + "-shm"}
}

func removeDBFiles() {
	for _, f := range dbFiles() {
		os.Remove(f)
	}
}

func moveAsideStaleDB() {
	if _, err := os.Stat(dbFile); err != nil {
		return
	}
	ts := time.Now().Format("20060102-150405")
	for _, f := range dbFiles() {
		if _, err := os.Stat(f); err == nil {
			_ = os.Rename(f, f+".bak-"+ts)
		}
	}
}

type Msg struct {
	ID     string
	Chat   string
	Sender string
	FromMe bool
	TS     time.Time
	Kind   string
	Body   string
	Media  []byte

	// Estado de entrega de los mensajes enviados:
	// 0 = desconocido, 1 = enviado, 2 = entregado, 3 = leído.
	Status int
	// Datos para descargar la imagen más tarde y miniatura de WhatsApp.
	DL    []byte
	Thumb []byte
}

func initSchema(db *sql.DB) error {
	if _, err := db.Exec(`CREATE TABLE IF NOT EXISTS wa_messages (
		id TEXT NOT NULL,
		chat TEXT NOT NULL,
		sender TEXT NOT NULL DEFAULT '',
		from_me INTEGER NOT NULL DEFAULT 0,
		ts INTEGER NOT NULL DEFAULT 0,
		kind TEXT NOT NULL DEFAULT 'text',
		body TEXT NOT NULL DEFAULT '',
		media BLOB,
		PRIMARY KEY (chat, id))`); err != nil {
		return err
	}
	if _, err := db.Exec(`CREATE INDEX IF NOT EXISTS wa_idx_chat_ts ON wa_messages (chat, ts)`); err != nil {
		return err
	}
	if err := migrateMessages(db); err != nil {
		return err
	}
	if _, err := db.Exec(`CREATE INDEX IF NOT EXISTS wa_idx_id ON wa_messages (id)`); err != nil {
		return err
	}
	// Solo indexa las imágenes que todavía están pendientes de descargar.
	if _, err := db.Exec(`CREATE INDEX IF NOT EXISTS wa_idx_dl ON wa_messages (ts) WHERE dl IS NOT NULL`); err != nil {
		return err
	}

	_, err := db.Exec(`CREATE TABLE IF NOT EXISTS wa_avatars_hd (
		jid TEXT PRIMARY KEY,
		data BLOB,
		fetched INTEGER NOT NULL DEFAULT 0)`)
	return err
}

// Añade las columnas nuevas a bases de datos creadas con versiones anteriores.
func migrateMessages(db *sql.DB) error {
	have := map[string]bool{}
	rows, err := db.Query(`SELECT name FROM pragma_table_info('wa_messages')`)
	if err != nil {
		return err
	}
	for rows.Next() {
		var n string
		if rows.Scan(&n) == nil {
			have[n] = true
		}
	}
	rows.Close()
	for _, c := range []struct{ name, def string }{
		{"status", "INTEGER NOT NULL DEFAULT 0"},
		{"dl", "BLOB"},
		{"thumb", "BLOB"},
	} {
		if have[c.name] {
			continue
		}
		if _, err := db.Exec(`ALTER TABLE wa_messages ADD COLUMN ` + c.name + ` ` + c.def); err != nil {
			return err
		}
	}
	return nil
}

type avatarRow struct {
	Data    []byte
	Fetched time.Time
}

func saveAvatar(db *sql.DB, jid string, data []byte, ts time.Time) error {
	_, err := db.Exec(`INSERT OR REPLACE INTO wa_avatars_hd (jid, data, fetched) VALUES (?, ?, ?)`,
		jid, data, ts.Unix())
	return err
}

func loadAvatarRows(db *sql.DB) map[string]avatarRow {
	out := map[string]avatarRow{}
	rows, err := db.Query(`SELECT jid, data, fetched FROM wa_avatars_hd`)
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var jid string
		var data []byte
		var ts int64
		if err := rows.Scan(&jid, &data, &ts); err != nil {
			continue
		}
		out[jid] = avatarRow{Data: data, Fetched: time.Unix(ts, 0)}
	}
	return out
}

func saveMsg(db *sql.DB, m Msg) error {
	fm := 0
	if m.FromMe {
		fm = 1
	}
	var dl, thumb []byte
	if len(m.Media) == 0 && len(m.DL) > 0 {
		dl = m.DL
	}
	if len(m.Thumb) > 0 {
		thumb = m.Thumb
	}
	if _, err := db.Exec(`INSERT OR IGNORE INTO wa_messages (id, chat, sender, from_me, ts, kind, body, media, status, dl, thumb)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		m.ID, m.Chat, m.Sender, fm, m.TS.Unix(), m.Kind, m.Body, m.Media, m.Status, dl, thumb); err != nil {
		return err
	}
	// Si el mensaje ya existía (por ejemplo de antes de esta versión), completa
	// los datos de descarga y la miniatura que le falten.
	if dl != nil || thumb != nil {
		_, err := db.Exec(`UPDATE wa_messages
			SET dl = CASE WHEN dl IS NULL AND (media IS NULL OR length(media) = 0) THEN ? ELSE dl END,
			    thumb = CASE WHEN thumb IS NULL OR length(thumb) = 0 THEN ? ELSE thumb END
			WHERE chat = ? AND id = ?`, dl, thumb, m.Chat, m.ID)
		return err
	}
	return nil
}

// Guarda la imagen descargada y deja de marcarla como pendiente.
func setMedia(db *sql.DB, chat, id string, data []byte) error {
	_, err := db.Exec(`UPDATE wa_messages SET media = ?, dl = NULL WHERE chat = ? AND id = ?`, data, chat, id)
	return err
}

// Descarta una descarga pendiente que ya no se puede completar.
func dropDL(db *sql.DB, chat, id string) error {
	_, err := db.Exec(`UPDATE wa_messages SET dl = NULL WHERE chat = ? AND id = ?`, chat, id)
	return err
}

// Solo sube el estado de un mensaje enviado; nunca lo baja.
// Busca por ID (no por chat), porque la confirmación puede llegar con otro
// identificador de chat (por ejemplo @lid) que el que guardamos al enviar.
func setStatus(db *sql.DB, id string, st int) (int64, error) {
	res, err := db.Exec(`UPDATE wa_messages SET status = ? WHERE id = ? AND from_me = 1 AND status < ?`,
		st, id, st)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

type pendingDL struct {
	Chat string
	ID   string
	Kind string
	DL   []byte
}

func pendingMedia(db *sql.DB, limit int) []pendingDL {
	rows, err := db.Query(`SELECT chat, id, kind, dl FROM wa_messages
		WHERE dl IS NOT NULL AND (media IS NULL OR length(media) = 0)
		ORDER BY ts DESC LIMIT ?`, limit)
	if err != nil {
		return nil
	}
	defer rows.Close()
	var out []pendingDL
	for rows.Next() {
		var p pendingDL
		if err := rows.Scan(&p.Chat, &p.ID, &p.Kind, &p.DL); err != nil {
			continue
		}
		out = append(out, p)
	}
	return out
}

func countImages(db *sql.DB, chat string) int {
	var n int
	if err := db.QueryRow(`SELECT count(*) FROM wa_messages WHERE chat = ? AND kind IN ('image', 'sticker')`, chat).Scan(&n); err != nil {
		return 0
	}
	return n
}

type galRow struct {
	ID     string
	TS     int64
	FromMe bool
	Sender string
	Body   string
	Kind   string
	Full   bool
	Thumb  bool
	Pend   bool
}

// Lista las imágenes de un chat sin leer los datos de las imágenes.
func galleryRows(db *sql.DB, chat string) []galRow {
	rows, err := db.Query(`SELECT id, ts, from_me, sender, body, kind,
		(media IS NOT NULL AND length(media) > 0),
		(thumb IS NOT NULL AND length(thumb) > 0),
		(dl IS NOT NULL)
		FROM wa_messages WHERE chat = ? AND kind IN ('image', 'sticker') ORDER BY ts DESC`, chat)
	if err != nil {
		return nil
	}
	defer rows.Close()
	var out []galRow
	for rows.Next() {
		var r galRow
		var fm, full, th, pend int
		if err := rows.Scan(&r.ID, &r.TS, &fm, &r.Sender, &r.Body, &r.Kind, &full, &th, &pend); err != nil {
			continue
		}
		r.FromMe, r.Full, r.Thumb, r.Pend = fm == 1, full == 1, th == 1, pend == 1
		out = append(out, r)
	}
	return out
}

// Devuelve la imagen completa (col = "media") o la miniatura (col = "thumb").
func galleryBlob(db *sql.DB, chat, id, col string) []byte {
	if col != "media" && col != "thumb" {
		return nil
	}
	var b []byte
	if err := db.QueryRow(`SELECT `+col+` FROM wa_messages WHERE chat = ? AND id = ?`, chat, id).Scan(&b); err != nil {
		return nil
	}
	return b
}

func loadMsgs(db *sql.DB, chat string, limit int) []Msg {
	rows, err := db.Query(`SELECT id, sender, from_me, ts, kind, body, media, status
		FROM wa_messages WHERE chat = ? ORDER BY ts DESC LIMIT ?`, chat, limit)
	if err != nil {
		return nil
	}
	defer rows.Close()
	var out []Msg
	for rows.Next() {
		var m Msg
		var fromMe int
		var ts int64
		if err := rows.Scan(&m.ID, &m.Sender, &fromMe, &ts, &m.Kind, &m.Body, &m.Media, &m.Status); err != nil {
			continue
		}
		m.Chat = chat
		m.FromMe = fromMe == 1
		m.TS = time.Unix(ts, 0)
		out = append(out, m)
	}
	for i, j := 0, len(out)-1; i < j; i, j = i+1, j-1 {
		out[i], out[j] = out[j], out[i]
	}
	return out
}

type lastRow struct {
	chat   string
	kind   string
	body   string
	ts     time.Time
	fromMe bool
}

func lastPerChat(db *sql.DB) []lastRow {
	rows, err := db.Query(`SELECT m.chat, m.kind, m.body, m.ts, m.from_me FROM wa_messages m
		WHERE m.ts = (SELECT MAX(ts) FROM wa_messages WHERE chat = m.chat)
		GROUP BY m.chat ORDER BY m.ts DESC`)
	if err != nil {
		return nil
	}
	defer rows.Close()
	var out []lastRow
	for rows.Next() {
		var r lastRow
		var ts int64
		var fm int
		if err := rows.Scan(&r.chat, &r.kind, &r.body, &ts, &fm); err != nil {
			continue
		}
		r.ts = time.Unix(ts, 0)
		r.fromMe = fm == 1
		out = append(out, r)
	}
	return out
}

func lidChats(db *sql.DB) []string {
	rows, err := db.Query(`SELECT DISTINCT chat FROM wa_messages WHERE chat LIKE '%@lid'`)
	if err != nil {
		return nil
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var c string
		if rows.Scan(&c) == nil {
			out = append(out, c)
		}
	}
	return out
}

func moveChat(db *sql.DB, from, to string) error {
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	if _, err := tx.Exec(`UPDATE OR IGNORE wa_messages SET chat = ? WHERE chat = ?`, to, from); err != nil {
		tx.Rollback()
		return err
	}

	if _, err := tx.Exec(`DELETE FROM wa_messages WHERE chat = ?`, from); err != nil {
		tx.Rollback()
		return err
	}
	return tx.Commit()
}

// Borra un mensaje (se usa si el envío falla después de guardarlo).
func deleteMsg(db *sql.DB, chat, id string) error {
	_, err := db.Exec(`DELETE FROM wa_messages WHERE chat = ? AND id = ?`, chat, id)
	return err
}
