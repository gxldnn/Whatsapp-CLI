package main

import (
	"archive/zip"
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/color"
	stdraw "image/draw"
	"image/jpeg"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
	"unicode"

	xdraw "golang.org/x/image/draw"
)

// Galería de imágenes de un chat. Se sirve solo en 127.0.0.1 (tu propio equipo),
// con una clave aleatoria en la dirección, y lee las imágenes directamente de
// session.db sin escribir nada en el disco.

const (
	galThumbSide  = 360
	galCacheLimit = 600
)

var gal struct {
	mu    sync.Mutex
	srv   *http.Server
	addr  string
	token string
	app   *App

	cache map[string][]byte
	order []string
}

func startGallery(a *App) error {
	gal.mu.Lock()
	defer gal.mu.Unlock()
	gal.app = a
	if gal.srv != nil {
		return nil
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return err
	}
	tok := make([]byte, 16)
	if _, err := rand.Read(tok); err != nil {
		ln.Close()
		return err
	}
	gal.token = hex.EncodeToString(tok)
	gal.addr = ln.Addr().String()
	gal.cache = map[string][]byte{}
	gal.order = nil
	gal.srv = &http.Server{
		Handler:           http.HandlerFunc(galleryHandler),
		ReadHeaderTimeout: 10 * time.Second,
	}
	go gal.srv.Serve(ln)
	return nil
}

func stopGallery() {
	gal.mu.Lock()
	defer gal.mu.Unlock()
	if gal.srv != nil {
		_ = gal.srv.Close()
		gal.srv = nil
	}
}

// Abre en el navegador la galería de las imágenes de un chat.
func openGallery(a *App, chat string) error {
	if err := startGallery(a); err != nil {
		return err
	}
	gal.mu.Lock()
	u := fmt.Sprintf("http://%s/%s/?c=%s", gal.addr, gal.token, url.QueryEscape(chat))
	gal.mu.Unlock()
	return openBrowserURL(u)
}

func galleryHandler(w http.ResponseWriter, r *http.Request) {
	gal.mu.Lock()
	token, app := gal.token, gal.app
	gal.mu.Unlock()

	// Protección contra DNS rebinding: solo se acepta el acceso por 127.0.0.1.
	if host, _, err := net.SplitHostPort(r.Host); err != nil || host != "127.0.0.1" {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	prefix := "/" + token + "/"
	if !strings.HasPrefix(r.URL.Path, prefix) {
		http.NotFound(w, r)
		return
	}
	h := w.Header()
	h.Set("Cache-Control", "no-store")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Referrer-Policy", "no-referrer")
	h.Set("Content-Security-Policy", "default-src 'none'; img-src 'self'; style-src 'unsafe-inline'; "+
		"script-src 'unsafe-inline'; connect-src 'self'; form-action 'self'; base-uri 'none'; frame-ancestors 'none'")

	chat := r.URL.Query().Get("c")
	switch strings.TrimPrefix(r.URL.Path, prefix) {
	case "":
		h.Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte(galleryHTML))
	case "list":
		galleryList(w, app, chat)
	case "img":
		galleryImage(w, r, app, chat)
	case "zip":
		galleryZip(w, r, app, chat)
	default:
		http.NotFound(w, r)
	}
}

type galItem struct {
	ID    string `json:"id"`
	TS    int64  `json:"ts"`
	Me    bool   `json:"me"`
	Who   string `json:"who"`
	Body  string `json:"body"`
	Kind  string `json:"kind"`
	Full  bool   `json:"full"`
	Thumb bool   `json:"thumb"`
	Pend  bool   `json:"pend"`
}

func galleryList(w http.ResponseWriter, a *App, chat string) {
	rows := galleryRows(a.db, chat)
	items := make([]galItem, 0, len(rows))
	pending := 0
	for _, r := range rows {
		who := ""
		if !r.FromMe {
			who = a.nameStr(r.Sender)
		}
		if r.Pend {
			pending++
		}
		items = append(items, galItem{r.ID, r.TS, r.FromMe, who, r.Body, r.Kind, r.Full, r.Thumb, r.Pend})
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	_ = json.NewEncoder(w).Encode(map[string]any{
		"name":    a.nameStr(chat),
		"items":   items,
		"pending": pending,
	})
}

func galleryImage(w http.ResponseWriter, r *http.Request, a *App, chat string) {
	q := r.URL.Query()
	id := q.Get("id")
	var data []byte
	switch q.Get("k") {
	case "full":
		data = galleryBlob(a.db, chat, id, "media")
	case "thumb":
		data = galleryThumb(a, chat, id)
	}
	if len(data) == 0 {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", http.DetectContentType(data))
	if q.Get("dl") == "1" {
		name := "imagen"
		for _, g := range galleryRows(a.db, chat) {
			if g.ID == id {
				name = galFileName(a, g, data)
				break
			}
		}
		w.Header().Set("Content-Disposition", `attachment; filename="`+name+`"`)
	}
	_, _ = w.Write(data)
}

// Miniatura nítida: se reduce la imagen completa si ya está descargada;
// si no, se usa la miniatura pequeña que manda WhatsApp.
func galleryThumb(a *App, chat, id string) []byte {
	key := chat + "/" + id
	gal.mu.Lock()
	if b, ok := gal.cache[key]; ok {
		gal.mu.Unlock()
		return b
	}
	gal.mu.Unlock()

	full := galleryBlob(a.db, chat, id, "media")
	if len(full) == 0 {
		return galleryBlob(a.db, chat, id, "thumb")
	}
	small, err := galScaleJPEG(full, galThumbSide)
	if err != nil {
		if t := galleryBlob(a.db, chat, id, "thumb"); len(t) > 0 {
			return t
		}
		return full
	}
	gal.mu.Lock()
	if _, ok := gal.cache[key]; !ok {
		gal.cache[key] = small
		gal.order = append(gal.order, key)
		if len(gal.order) > galCacheLimit {
			delete(gal.cache, gal.order[0])
			gal.order = gal.order[1:]
		}
	}
	gal.mu.Unlock()
	return small
}

func galScaleJPEG(data []byte, side int) ([]byte, error) {
	img, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	b := img.Bounds()
	if b.Dx() <= 0 || b.Dy() <= 0 {
		return nil, errors.New("imagen vacía")
	}
	s := float64(side) / float64(max(b.Dx(), b.Dy()))
	if s > 1 {
		s = 1
	}
	tw, th := max(1, int(float64(b.Dx())*s)), max(1, int(float64(b.Dy())*s))
	dst := image.NewRGBA(image.Rect(0, 0, tw, th))
	stdraw.Draw(dst, dst.Bounds(), &image.Uniform{C: color.RGBA{28, 28, 36, 255}}, image.Point{}, stdraw.Src)
	xdraw.CatmullRom.Scale(dst, dst.Bounds(), img, b, xdraw.Over, nil)
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, dst, &jpeg.Options{Quality: 82}); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func galSafeName(s string) string {
	var sb strings.Builder
	for _, r := range s {
		switch {
		case unicode.IsLetter(r) || unicode.IsDigit(r) || r == '-' || r == '_':
			sb.WriteRune(r)
		case r == ' ' || r == '.' || r == '+':
			sb.WriteRune('_')
		}
		if sb.Len() >= 40 {
			break
		}
	}
	if sb.Len() == 0 {
		return "chat"
	}
	return sb.String()
}

func galFileName(a *App, g galRow, data []byte) string {
	who := "yo"
	if !g.FromMe {
		who = a.nameStr(g.Sender)
	}
	ext := ".jpg"
	switch http.DetectContentType(data) {
	case "image/png":
		ext = ".png"
	case "image/gif":
		ext = ".gif"
	case "image/webp":
		ext = ".webp"
	}
	return time.Unix(g.TS, 0).Format("2006-01-02_15-04-05") + "_" + galSafeName(who) + ext
}

// Descarga solo las imágenes marcadas en un ZIP (solo si tú lo pides).
func galleryZip(w http.ResponseWriter, r *http.Request, a *App, chat string) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	_ = r.ParseForm()
	want := map[string]bool{}
	for _, id := range strings.Split(r.PostForm.Get("ids"), ",") {
		if id != "" {
			want[id] = true
		}
	}
	if len(want) == 0 {
		http.Error(w, "nothing selected", http.StatusBadRequest)
		return
	}
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Disposition", `attachment; filename="`+galSafeName(a.nameStr(chat))+`_imagenes.zip"`)
	zw := zip.NewWriter(w)
	defer zw.Close()
	used := map[string]int{}
	for _, g := range galleryRows(a.db, chat) {
		if !want[g.ID] {
			continue
		}
		data := galleryBlob(a.db, chat, g.ID, "media")
		if len(data) == 0 {
			continue
		}
		name := galFileName(a, g, data)
		if n := used[name]; n > 0 {
			dot := strings.LastIndex(name, ".")
			name = fmt.Sprintf("%s_%d%s", name[:dot], n+1, name[dot:])
		}
		used[name]++
		fw, err := zw.CreateHeader(&zip.FileHeader{Name: name, Method: zip.Store, Modified: time.Unix(g.TS, 0)})
		if err != nil {
			return
		}
		if _, err := fw.Write(data); err != nil {
			return
		}
	}
}
