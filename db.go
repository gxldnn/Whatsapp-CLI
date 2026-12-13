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

// deriveKey: misma derivación que la versión anterior (Argon2id 64 MiB, 3 it, 4 hilos),
// así tu session.db actual sigue abriéndose con tu contraseña.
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
		// Clave incorrecta => el archivo "no parece una base de datos".
		if strings.Contains(msg, "not a database") || strings.Contains(msg, "malformed") || strings.Contains(msg, "corrupt") {
			return nil, errors.New(T("wrong_pw"))
		}
		// Cualquier otra cosa (archivo bloqueado, permisos...) se muestra tal cual.
		return nil, fmt.Errorf(T("db_error"), err)
	}
	return db, nil
}

func dbFiles() []string {
	return []string{dbFile, dbFile + "-journal", dbFile + "-wal", dbFile + "-shm"}
}

// removeDBFiles borra la base y sus archivos auxiliares.
func removeDBFiles() {
	for _, f := range dbFiles() {
		os.Remove(f)
	}
}

// moveAsideStaleDB: si vamos a crear una contraseña nueva pero ya existe un
// session.db (sin su salt no se puede abrir con ninguna contraseña), lo
// apartamos como copia en vez de borrarlo, para empezar con una base limpia.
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

// Msg es un mensaje guardado en nuestra propia tabla (dentro de la base cifrada).
type Msg struct {
	ID     string
	Chat   string
	Sender string
	FromMe bool
	TS     time.Time
	Kind   string // text | image | sticker | other
	Body   string
	Media  []byte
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
	// Fotos de perfil (miniaturas) de contactos y grupos. data NULL = sin foto.
	_, err := db.Exec(`CREATE TABLE IF NOT EXISTS wa_avatars_hd (
		jid TEXT PRIMARY KEY,
		data BLOB,
		fetched INTEGER NOT NULL DEFAULT 0)`)
	return err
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
	_, err := db.Exec(`INSERT OR IGNORE INTO wa_messages (id, chat, sender, from_me, ts, kind, body, media)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		m.ID, m.Chat, m.Sender, fm, m.TS.Unix(), m.Kind, m.Body, m.Media)
	return err
}

func loadMsgs(db *sql.DB, chat string, limit int) []Msg {
	rows, err := db.Query(`SELECT id, sender, from_me, ts, kind, body, media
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
		if err := rows.Scan(&m.ID, &m.Sender, &fromMe, &ts, &m.Kind, &m.Body, &m.Media); err != nil {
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

// lidChats devuelve los chats guardados bajo un ID interno (@lid).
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

// moveChat pasa todos los mensajes de un chat a otro (fusión de duplicados).
func moveChat(db *sql.DB, from, to string) error {
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	if _, err := tx.Exec(`UPDATE OR IGNORE wa_messages SET chat = ? WHERE chat = ?`, to, from); err != nil {
		tx.Rollback()
		return err
	}
	// Lo que no se pudo mover es un duplicado exacto (mismo id): se descarta.
	if _, err := tx.Exec(`DELETE FROM wa_messages WHERE chat = ?`, from); err != nil {
		tx.Rollback()
		return err
	}
	return tx.Commit()
}
