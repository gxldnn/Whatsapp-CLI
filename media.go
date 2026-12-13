package main

import (
	"errors"
	"sync"
	"time"

	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"google.golang.org/protobuf/proto"
)

const maxMediaSize = 25 << 20

// Guarda lo mínimo para poder descargar la imagen más tarde (sin la miniatura
// ni el contexto, que ocupan espacio) y devuelve aparte la miniatura de WhatsApp.
func packDL(dl whatsmeow.DownloadableMessage) (raw, thumb []byte) {
	switch x := dl.(type) {
	case *waE2E.ImageMessage:
		thumb = x.GetJPEGThumbnail()
		c := proto.Clone(x).(*waE2E.ImageMessage)
		c.JPEGThumbnail = nil
		c.ContextInfo = nil
		raw, _ = proto.Marshal(c)
	case *waE2E.StickerMessage:
		c := proto.Clone(x).(*waE2E.StickerMessage)
		c.ContextInfo = nil
		raw, _ = proto.Marshal(c)
	}
	return raw, thumb
}

func unpackDL(kind string, raw []byte) (whatsmeow.DownloadableMessage, error) {
	if kind == "sticker" {
		m := &waE2E.StickerMessage{}
		if err := proto.Unmarshal(raw, m); err != nil {
			return nil, err
		}
		return m, nil
	}
	m := &waE2E.ImageMessage{}
	if err := proto.Unmarshal(raw, m); err != nil {
		return nil, err
	}
	return m, nil
}

// Arranca (una sola vez) el proceso que descarga en segundo plano las
// imágenes pendientes y las guarda en la base de datos.
func (a *App) startMedia() {
	a.mediaOnce.Do(func() { go a.mediaLoop() })
	a.kickMedia()
}

func (a *App) kickMedia() {
	select {
	case a.mediaKick <- struct{}{}:
	default:
	}
}

func (a *App) mediaLoop() {
	failed := map[string]time.Time{}
	tick := time.NewTicker(2 * time.Minute)
	defer tick.Stop()
	for {
		a.mediaPass(failed)
		select {
		case <-a.ctx.Done():
			return
		case <-a.mediaKick:
		case <-tick.C:
		}
	}
}

func isPermanentDownloadErr(err error) bool {
	return errors.Is(err, whatsmeow.ErrMediaDownloadFailedWith403) ||
		errors.Is(err, whatsmeow.ErrMediaDownloadFailedWith404) ||
		errors.Is(err, whatsmeow.ErrMediaDownloadFailedWith410) ||
		errors.Is(err, whatsmeow.ErrNoURLPresent) ||
		errors.Is(err, whatsmeow.ErrInvalidMediaSHA256) ||
		errors.Is(err, whatsmeow.ErrInvalidMediaEncSHA256) ||
		errors.Is(err, whatsmeow.ErrInvalidMediaHMAC)
}

// Descarga todas las imágenes pendientes, de las más nuevas a las más viejas,
// con 3 descargas a la vez. Los fallos temporales se reintentan pasados 10 min.
func (a *App) mediaPass(failed map[string]time.Time) {
	for {
		if !a.client.IsConnected() {
			return
		}
		rows := pendingMedia(a.db, 60+len(failed))
		var todo []pendingDL
		for _, r := range rows {
			if t, ok := failed[r.Chat+"/"+r.ID]; ok && time.Since(t) < 10*time.Minute {
				continue
			}
			todo = append(todo, r)
			if len(todo) == 60 {
				break
			}
		}
		if len(todo) == 0 {
			return
		}

		var wg sync.WaitGroup
		var mu sync.Mutex
		sem := make(chan struct{}, 3)
		for _, r := range todo {
			wg.Add(1)
			sem <- struct{}{}
			go func(r pendingDL) {
				defer wg.Done()
				defer func() { <-sem }()
				if !a.fetchOne(r) {
					mu.Lock()
					failed[r.Chat+"/"+r.ID] = time.Now()
					mu.Unlock()
				}
			}(r)
		}
		wg.Wait()
		a.refreshSoon()

		if a.ctx.Err() != nil {
			return
		}
	}
}

// Devuelve false si el fallo es temporal y conviene reintentar más tarde.
func (a *App) fetchOne(r pendingDL) bool {
	msg, err := unpackDL(r.Kind, r.DL)
	if err != nil {
		_ = dropDL(a.db, r.Chat, r.ID)
		return true
	}
	data, err := a.client.Download(a.ctx, msg)
	if err != nil {
		if isPermanentDownloadErr(err) {
			// La imagen ya no está en los servidores: se queda la miniatura.
			_ = dropDL(a.db, r.Chat, r.ID)
			return true
		}
		return false
	}
	if len(data) == 0 || len(data) > maxMediaSize {
		_ = dropDL(a.db, r.Chat, r.ID)
		return true
	}
	if err := setMedia(a.db, r.Chat, r.ID, data); err != nil {
		return false
	}
	return true
}
