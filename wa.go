package main

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"image"
	"image/jpeg"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/appstate"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/store/sqlstore"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
	waLog "go.mau.fi/whatsmeow/util/log"
	xdraw "golang.org/x/image/draw"
	"google.golang.org/protobuf/proto"
)

const avatarTTL = 24 * time.Hour

// Guarda la conexión y los datos principales de WhatsApp.
type App struct {
	ctx    context.Context
	db     *sql.DB
	client *whatsmeow.Client

	mu    sync.Mutex
	names map[string]string
	known []types.JID

	namesTimer *time.Timer

	avatars   map[string]avatarRow
	avPending []string
	avQueued  map[string]bool
	avRunning bool

	mediaOnce sync.Once
	mediaKick chan struct{}
	refTimer  *time.Timer
}

type chatItem struct {
	JID   string
	Name  string
	Last  string
	TS    time.Time
	Group bool
}

func unlockCmd(pw string, create bool) tea.Cmd {
	return func() tea.Msg {
		if create {
			moveAsideStaleDB()
		}
		fail := func(err error) tea.Msg {
			if create {

				os.Remove(saltFile)
				removeDBFiles()
			}
			return unlockErrMsg{err}
		}
		key, err := deriveKey(pw, create)
		if err != nil {
			return unlockErrMsg{err}
		}
		db, err := openDB(key)
		if err != nil {
			return fail(err)
		}
		if err := initSchema(db); err != nil {
			db.Close()
			return fail(err)
		}
		ctx := context.Background()
		container := sqlstore.NewWithDB(db, "sqlite3", waLog.Noop)
		if err := container.Upgrade(ctx); err != nil {
			db.Close()
			return fail(err)
		}
		dev, err := container.GetFirstDevice(ctx)
		if err != nil {
			db.Close()
			return fail(err)
		}
		cli := whatsmeow.NewClient(dev, waLog.Noop)
		app := &App{
			ctx:      ctx,
			db:       db,
			client:   cli,
			names:    map[string]string{},
			avatars:  loadAvatarRows(db),
			avQueued: map[string]bool{},

			mediaKick: make(chan struct{}, 1),
		}
		cli.AddEventHandler(app.handle)
		debugf("=== arranque: build con registro de eventos v3 ===")
		return unlockedMsg{app}
	}
}

func connectCmd(a *App) tea.Cmd {
	return func() tea.Msg {
		if a.client.Store.ID == nil {
			qrChan, err := a.client.GetQRChannel(a.ctx)
			if err != nil {
				return fatalMsg(fmt.Sprintf(T("err_qr"), err.Error()))
			}
			if err := a.client.Connect(); err != nil {
				return fatalMsg(fmt.Sprintf(T("err_connect"), err.Error()))
			}
			go func() {
				for evt := range qrChan {
					switch evt.Event {
					case "code":
						prog.Send(qrMsg(evt.Code))
					case "timeout":
						prog.Send(fatalMsg(T("err_qr_expired")))
					}
				}
			}()
			return nil
		}
		if err := a.client.Connect(); err != nil {
			return fatalMsg(fmt.Sprintf(T("err_connect"), err.Error()))
		}
		return nil
	}
}

func loadNamesCmd(a *App) tea.Cmd {
	return func() tea.Msg {
		a.loadNames()
		return refreshMsg{}
	}
}

func (a *App) handle(evt interface{}) {
	switch evt.(type) {
	case *events.HistorySync:
	default:
		debugf("evento %T", evt)
	}
	switch v := evt.(type) {
	case *events.Connected:
		prog.Send(connectedMsg{})
		go a.syncAppState()
		a.startMedia()
	case *events.PairSuccess:
		prog.Send(connectedMsg{})
	case *events.Disconnected:
		prog.Send(connStateMsg{false})
	case *events.LoggedOut:
		prog.Send(fatalMsg(T("err_logged_out")))
	case *events.Message:
		if m, ok := a.toMsg(v, true); ok {
			if saveMsg(a.db, m) == nil {
				prog.Send(newMsg{m})
			}
		}
	case *events.HistorySync:
		a.onHistory(v)
	case *events.Receipt:
		a.onReceipt(v)

	case *events.Contact:

		if v.Action != nil {
			if n := firstNonEmpty(v.Action.GetFullName(), v.Action.GetFirstName()); n != "" {
				a.setName(a.norm(v.JID).String(), n, true)
			}
		}
		a.scheduleNames()
	case *events.PushName:
		if v.NewPushName != "" {
			a.setName(a.norm(v.JID).String(), v.NewPushName, false)
		}
		a.scheduleNames()
	case *events.AppStateSyncComplete, *events.JoinedGroup, *events.GroupInfo:
		a.scheduleNames()
	}
}

func (a *App) syncAppState() {
	for _, n := range appstate.AllPatchNames {
		_ = a.client.FetchAppState(a.ctx, n, false, false)
	}
	a.scheduleNames()
}

func (a *App) scheduleNames() {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.namesTimer != nil {
		a.namesTimer.Stop()
	}
	a.namesTimer = time.AfterFunc(1500*time.Millisecond, func() {
		a.loadNames()
		prog.Send(refreshMsg{})
	})
}

func (a *App) onHistory(v *events.HistorySync) {
	for _, p := range v.Data.GetPushnames() {
		if j, err := types.ParseJID(p.GetID()); err == nil && p.GetPushname() != "" {
			a.setName(a.norm(j).String(), p.GetPushname(), false)
		}
	}
	for _, conv := range v.Data.GetConversations() {
		cj, err := types.ParseJID(conv.GetID())
		if err != nil {
			continue
		}
		if n := conv.GetName(); n != "" {
			a.setName(a.norm(cj).String(), n, false)
		}
		for _, hm := range conv.GetMessages() {
			evt, err := a.client.ParseWebMessage(cj, hm.GetMessage())
			if err != nil {
				continue
			}
			if m, ok := a.toMsg(evt, false); ok {
				if m.FromMe {
					m.Status = mapWebStatus(int32(hm.GetMessage().GetStatus()))
				}
				_ = saveMsg(a.db, m)
			}
		}
	}
	prog.Send(refreshMsg{})
	a.scheduleNames()
	a.kickMedia()
}

// Convierte el estado de WhatsApp Web (2 = enviado, 3 = entregado, 4/5 = leído)
// a nuestros estados 1, 2 y 3.
func mapWebStatus(s int32) int {
	switch {
	case s >= 4:
		return 3
	case s == 3:
		return 2
	default:
		return 1
	}
}

// Registro de diagnóstico: se escribe siempre en debug.log, junto al .exe
// (o en la carpeta actual si no se puede). Bórralo cuando ya no lo necesites.
func debugf(format string, args ...any) {
	path := "debug.log"
	if exe, err := os.Executable(); err == nil {
		path = filepath.Join(filepath.Dir(exe), "debug.log")
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		f, err = os.OpenFile("debug.log", os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
		if err != nil {
			return
		}
	}
	defer f.Close()
	fmt.Fprintf(f, time.Now().Format("15:04:05 ")+format+"\n", args...)
}

// Actualiza los ✓ cuando llegan confirmaciones de entrega o lectura.
func (a *App) onReceipt(v *events.Receipt) {
	st := 0
	if !v.IsFromMe {
		switch string(v.Type) {
		case "", "delivery", "inactive":
			st = 2
		case "read", "played":
			st = 3
		}
	}
	rows := int64(0)
	if st > 0 {
		for _, id := range v.MessageIDs {
			n, _ := setStatus(a.db, id, st)
			rows += n
		}
		if rows > 0 {
			a.refreshSoon()
		}
	}
	debugf("receipt type=%q chat=%s sender=%s fromMe=%v ids=%v -> status %d, %d filas", v.Type, v.Chat, v.Sender, v.IsFromMe, v.MessageIDs, st, rows)
}

// Pide refrescar la pantalla, agrupando avisos seguidos en uno solo.
func (a *App) refreshSoon() {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.refTimer != nil {
		return
	}
	a.refTimer = time.AfterFunc(400*time.Millisecond, func() {
		a.mu.Lock()
		a.refTimer = nil
		a.mu.Unlock()
		prog.Send(refreshMsg{})
	})
}

func unwrap(m *waE2E.Message) *waE2E.Message {
	for i := 0; i < 5 && m != nil; i++ {
		switch {
		case m.GetDeviceSentMessage().GetMessage() != nil:
			m = m.GetDeviceSentMessage().GetMessage()
		case m.GetEphemeralMessage().GetMessage() != nil:
			m = m.GetEphemeralMessage().GetMessage()
		case m.GetViewOnceMessage().GetMessage() != nil:
			m = m.GetViewOnceMessage().GetMessage()
		case m.GetViewOnceMessageV2().GetMessage() != nil:
			m = m.GetViewOnceMessageV2().GetMessage()
		case m.GetDocumentWithCaptionMessage().GetMessage() != nil:
			m = m.GetDocumentWithCaptionMessage().GetMessage()
		default:
			return m
		}
	}
	return m
}

func describe(m *waE2E.Message) (kind, body string, dl whatsmeow.DownloadableMessage) {
	switch {
	case m.GetConversation() != "":
		return "text", m.GetConversation(), nil
	case m.GetExtendedTextMessage() != nil:
		return "text", m.GetExtendedTextMessage().GetText(), nil
	case m.GetImageMessage() != nil:
		im := m.GetImageMessage()
		return "image", im.GetCaption(), im
	case m.GetStickerMessage() != nil:
		return "sticker", "", m.GetStickerMessage()
	case m.GetVideoMessage() != nil:
		return "other", strings.TrimSpace("[Vídeo] " + m.GetVideoMessage().GetCaption()), nil
	case m.GetAudioMessage() != nil:
		return "other", "[Audio]", nil
	case m.GetDocumentMessage() != nil:
		return "other", "[Documento] " + m.GetDocumentMessage().GetFileName(), nil
	case m.GetContactMessage() != nil:
		return "other", "[Contacto]", nil
	case m.GetLocationMessage() != nil:
		return "other", "[Ubicación]", nil
	}
	return "", "", nil
}

func locBody(s string) string {
	return strings.NewReplacer(
		"[Vídeo]", T("pv_video"),
		"[Audio]", T("pv_audio"),
		"[Documento]", T("pv_document"),
		"[Contacto]", T("pv_contact"),
		"[Ubicación]", T("pv_location"),
	).Replace(s)
}

func (a *App) toMsg(v *events.Message, download bool) (Msg, bool) {
	m := unwrap(v.Message)
	if m == nil {
		return Msg{}, false
	}
	kind, body, dl := describe(m)
	if kind == "" {
		return Msg{}, false
	}
	chat := a.norm(v.Info.Chat)
	sender := a.norm(v.Info.Sender)

	if chat.Server == types.HiddenUserServer {
		alt := v.Info.SenderAlt
		if v.Info.IsFromMe {
			alt = v.Info.RecipientAlt
		}
		if alt.Server == types.DefaultUserServer && alt.User != "" {
			a.learnLID(v.Info.Chat, alt)
			chat = alt.ToNonAD()
		}
	}
	if sender.Server == types.HiddenUserServer && !v.Info.IsFromMe {
		alt := v.Info.SenderAlt
		if alt.Server == types.DefaultUserServer && alt.User != "" {
			a.learnLID(v.Info.Sender, alt)
			sender = alt.ToNonAD()
		}
	}
	if chat.Server != types.DefaultUserServer && chat.Server != types.GroupServer && chat.Server != types.HiddenUserServer {
		return Msg{}, false
	}
	if !v.Info.IsFromMe && v.Info.PushName != "" {
		a.setName(sender.String(), v.Info.PushName, false)
	}
	msg := Msg{
		ID:     v.Info.ID,
		Chat:   chat.String(),
		Sender: sender.String(),
		FromMe: v.Info.IsFromMe,
		TS:     v.Info.Timestamp,
		Kind:   kind,
		Body:   body,
	}
	if v.Info.IsFromMe {
		msg.Status = 1
	}
	if dl != nil {
		msg.DL, msg.Thumb = packDL(dl)
	}
	if download && dl != nil {
		if data, err := a.client.Download(a.ctx, dl); err == nil && len(data) <= 25<<20 {
			msg.Media = data
		}
	}
	return msg, true
}

func (a *App) norm(j types.JID) types.JID {
	j = j.ToNonAD()
	if j.Server == types.HiddenUserServer {
		if pn, err := a.client.Store.LIDs.GetPNForLID(a.ctx, j); err == nil && !pn.IsEmpty() {
			return pn.ToNonAD()
		}
	}
	return j
}

func (a *App) setName(key, n string, force bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if force || a.names[key] == "" {
		a.names[key] = n
	}
}

func (a *App) nameStr(s string) string {
	a.mu.Lock()
	n := a.names[s]
	a.mu.Unlock()
	if n != "" {
		return n
	}
	if j, err := types.ParseJID(s); err == nil {
		if j.Server == types.DefaultUserServer {
			return "+" + j.User
		}
		return j.User
	}
	return s
}

func firstNonEmpty(v ...string) string {
	for _, s := range v {
		if s != "" {
			return s
		}
	}
	return ""
}

func (a *App) learnLID(lid, pn types.JID) {
	_ = a.client.Store.LIDs.PutLIDMapping(a.ctx, lid.ToNonAD(), pn.ToNonAD())
	a.scheduleNames()
}

func (a *App) mergeLIDChats() {
	for _, c := range lidChats(a.db) {
		j, err := types.ParseJID(c)
		if err != nil {
			continue
		}
		pn, err := a.client.Store.LIDs.GetPNForLID(a.ctx, j)
		if err != nil || pn.IsEmpty() {
			continue
		}
		_ = moveChat(a.db, c, pn.ToNonAD().String())
	}
}

func (a *App) loadNames() {
	a.mergeLIDChats()
	var known []types.JID
	seen := map[string]bool{}
	if cs, err := a.client.Store.Contacts.GetAllContacts(a.ctx); err == nil {
		for jid, c := range cs {
			j := a.norm(jid)
			n := firstNonEmpty(c.FullName, c.FirstName, c.BusinessName, c.PushName)
			if n == "" {
				continue
			}
			inBook := c.FullName != "" || c.FirstName != ""

			a.setName(j.String(), n, inBook)
			if inBook && j.Server == types.DefaultUserServer && !seen[j.String()] {
				seen[j.String()] = true
				known = append(known, j)
			}
		}
	}
	if gs, err := a.client.GetJoinedGroups(a.ctx); err == nil {
		for _, g := range gs {
			a.setName(g.JID.String(), g.Name, true)
			known = append(known, g.JID)
		}
	}
	a.mu.Lock()
	if len(known) > 0 || len(a.known) == 0 {
		a.known = known
	}
	a.mu.Unlock()
}

func previewOf(kind, body string, fromMe bool) string {
	s := strings.ReplaceAll(body, "\n", " ")
	switch kind {
	case "image":
		if s == "" {
			s = T("img")
		} else {
			s = T("img") + " " + s
		}
	case "sticker":
		s = T("sticker")
	case "other":
		s = locBody(s)
	}
	if fromMe {
		s = T("you") + s
	}
	return s
}

func (a *App) chatList() []chatItem {
	seen := map[string]bool{}
	var out []chatItem
	for _, r := range lastPerChat(a.db) {
		seen[r.chat] = true
		out = append(out, chatItem{
			JID:   r.chat,
			Name:  a.nameStr(r.chat),
			Last:  previewOf(r.kind, r.body, r.fromMe),
			TS:    r.ts,
			Group: strings.HasSuffix(r.chat, "@g.us"),
		})
	}
	a.mu.Lock()
	known := append([]types.JID(nil), a.known...)
	a.mu.Unlock()
	var rest []chatItem
	for _, j := range known {
		s := j.String()
		if !seen[s] {
			seen[s] = true
			rest = append(rest, chatItem{JID: s, Name: a.nameStr(s), Group: j.Server == types.GroupServer})
		}
	}
	sort.Slice(rest, func(i, j int) bool {
		return strings.ToLower(rest[i].Name) < strings.ToLower(rest[j].Name)
	})
	return append(out, rest...)
}

func (a *App) avatarData(jid string) []byte {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.avatars[jid].Data
}

func (a *App) queueAvatars(jids []string) {
	a.mu.Lock()
	for _, j := range jids {
		if a.avQueued[j] {
			continue
		}
		if r, ok := a.avatars[j]; ok && time.Since(r.Fetched) < avatarTTL {
			continue
		}
		a.avQueued[j] = true
		a.avPending = append(a.avPending, j)
	}
	start := !a.avRunning && len(a.avPending) > 0
	if start {
		a.avRunning = true
	}
	a.mu.Unlock()
	if start {
		go a.avatarWorker()
	}
}

func (a *App) avatarWorker() {
	for {
		a.mu.Lock()
		if len(a.avPending) == 0 {
			a.avRunning = false
			a.mu.Unlock()
			return
		}
		jid := a.avPending[0]
		a.avPending = a.avPending[1:]
		a.mu.Unlock()

		data, err := a.fetchAvatar(jid)
		if errors.Is(err, whatsmeow.ErrNotConnected) {

			a.mu.Lock()
			a.avPending = nil
			a.avQueued = map[string]bool{}
			a.avRunning = false
			a.mu.Unlock()
			return
		}
		now := time.Now()
		a.mu.Lock()
		delete(a.avQueued, jid)
		if err != nil {

			old := a.avatars[jid]
			a.avatars[jid] = avatarRow{Data: old.Data, Fetched: now.Add(-avatarTTL + 10*time.Minute)}
			a.mu.Unlock()
		} else {
			a.avatars[jid] = avatarRow{Data: data, Fetched: now}
			a.mu.Unlock()
			_ = saveAvatar(a.db, jid, data, now)
			prog.Send(avatarMsg{})
		}
		time.Sleep(300 * time.Millisecond)
	}
}

func (a *App) fetchAvatar(jidStr string) ([]byte, error) {
	jid, err := types.ParseJID(jidStr)
	if err != nil {
		return nil, nil
	}
	ctx, cancel := context.WithTimeout(a.ctx, 25*time.Second)
	defer cancel()
	info, err := a.client.GetProfilePictureInfo(ctx, jid, &whatsmeow.GetProfilePictureParams{Preview: false})
	if errors.Is(err, whatsmeow.ErrProfilePictureNotSet) || errors.Is(err, whatsmeow.ErrProfilePictureUnauthorized) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if info == nil || info.URL == "" {
		return nil, nil
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, info.URL, nil)
	if err != nil {
		return nil, err
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("http %d", resp.StatusCode)
	}
	return io.ReadAll(io.LimitReader(resp.Body, 8<<20))
}

func sendTextCmd(a *App, chat, text string) tea.Cmd {
	return func() tea.Msg {
		jid, err := types.ParseJID(chat)
		if err != nil {
			return errMsg{err}
		}
		// Se guarda ANTES de enviar: la confirmación de entrega puede llegar antes
		// de que SendMessage devuelva, y si el mensaje aún no está en la base de
		// datos la confirmación se perdería y se quedaría en ✓ para siempre.
		id := a.client.GenerateMessageID()
		m := Msg{ID: id, Chat: chat, Sender: a.me(), FromMe: true, TS: time.Now(), Kind: "text", Body: text, Status: 1}
		_ = saveMsg(a.db, m)
		debugf("enviando id=%s chat=%s", id, chat)
		resp, err := a.client.SendMessage(a.ctx, jid, &waE2E.Message{Conversation: proto.String(text)}, whatsmeow.SendRequestExtra{ID: id})
		debugf("enviado id=%s err=%v", id, err)
		if err != nil {
			_ = deleteMsg(a.db, chat, id)
			return errMsg{fmt.Errorf(T("err_send")+": %w", err)}
		}
		m.TS = resp.Timestamp
		return newMsg{m}
	}
}

func (a *App) me() string {
	if a.client.Store.ID == nil {
		return ""
	}
	return a.client.Store.ID.ToNonAD().String()
}

func sendImageCmd(a *App, chat, path string) tea.Cmd {
	return func() tea.Msg {
		jid, err := types.ParseJID(chat)
		if err != nil {
			return errMsg{err}
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return errMsg{fmt.Errorf(T("err_read_img")+": %w", err)}
		}
		mime := http.DetectContentType(data)
		if !strings.HasPrefix(mime, "image/") {
			return errMsg{fmt.Errorf(T("err_not_img"), mime)}
		}
		ic, _, err := image.DecodeConfig(bytes.NewReader(data))
		if err != nil {
			return errMsg{fmt.Errorf(T("err_img_fmt")+": %w", err)}
		}
		up, err := a.client.Upload(a.ctx, data, whatsmeow.MediaImage)
		if err != nil {
			return errMsg{fmt.Errorf(T("err_upload")+": %w", err)}
		}
		im := &waE2E.ImageMessage{
			URL:           proto.String(up.URL),
			DirectPath:    proto.String(up.DirectPath),
			MediaKey:      up.MediaKey,
			Mimetype:      proto.String(mime),
			FileEncSHA256: up.FileEncSHA256,
			FileSHA256:    up.FileSHA256,
			FileLength:    proto.Uint64(up.FileLength),
			Width:         proto.Uint32(uint32(ic.Width)),
			Height:        proto.Uint32(uint32(ic.Height)),
			JPEGThumbnail: makeThumb(data),
		}
		id := a.client.GenerateMessageID()
		m := Msg{ID: id, Chat: chat, Sender: a.me(), FromMe: true, TS: time.Now(), Kind: "image", Media: data, Status: 1, Thumb: im.JPEGThumbnail}
		_ = saveMsg(a.db, m)
		resp, err := a.client.SendMessage(a.ctx, jid, &waE2E.Message{ImageMessage: im}, whatsmeow.SendRequestExtra{ID: id})
		if err != nil {
			_ = deleteMsg(a.db, chat, id)
			return errMsg{fmt.Errorf(T("err_send")+": %w", err)}
		}
		m.TS = resp.Timestamp
		return newMsg{m}
	}
}

func makeThumb(data []byte) []byte {
	img, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil
	}
	b := img.Bounds()
	s := 72.0 / float64(max(b.Dx(), b.Dy()))
	if s > 1 {
		s = 1
	}
	w, h := max(1, int(float64(b.Dx())*s)), max(1, int(float64(b.Dy())*s))
	dst := image.NewRGBA(image.Rect(0, 0, w, h))
	xdraw.ApproxBiLinear.Scale(dst, dst.Bounds(), img, b, xdraw.Over, nil)
	var buf bytes.Buffer
	if jpeg.Encode(&buf, dst, &jpeg.Options{Quality: 60}) != nil {
		return nil
	}
	return buf.Bytes()
}
