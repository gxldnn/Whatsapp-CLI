package main

import (
	"bytes"
	"fmt"
	"strings"
	"time"
	"unicode"

	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
	figure "github.com/common-nighthawk/go-figure"
	"github.com/mdp/qrterminal/v3"
)

// ---------- mensajes internos de Bubble Tea ----------

type (
	unlockedMsg    struct{ app *App }
	unlockErrMsg   struct{ err error }
	qrMsg          string
	connectedMsg   struct{}
	connStateMsg   struct{ online bool }
	welcomeDoneMsg struct{}
	refreshMsg     struct{}
	newMsg         struct{ m Msg }
	errMsg         struct{ err error }
	fatalMsg       string
	tickMsg        time.Time
	avatarMsg      struct{}
)

func tickCmd() tea.Cmd {
	return tea.Tick(20*time.Second, func(t time.Time) tea.Msg { return tickMsg(t) })
}

type state int

const (
	stLogin state = iota
	stUnlocking
	stQR
	stConnecting
	stWelcome
	stMain
	stFatal
)

type focus int

const (
	fChat focus = iota // conversación: permite escribir y desplazar mensajes
	fMenu              // navegación entre secciones
	fSearch
	fSettings
	fList // selección de chats/contactos: solo navegar y abrir con Enter
)

type model struct {
	w, h int
	st   state
	app  *App

	// login
	creating bool
	step     int
	pw1      string
	pwInput  textinput.Model
	err      string
	qr       string
	fatal    string

	// principal
	chats          []chatItem
	sel            int // índice dentro de vis()
	tab            int // 0 chats, 1 grupos, 2 contactos
	menuSel        int
	focus          focus
	menuFromList   bool // al cerrar el menú, volver al selector de chats o a la conversación
	searchFromList bool
	online         bool
	cur            string
	msgs           []Msg
	scroll         int
	unread         map[string]int
	input          textinput.Model
	search         textinput.Model
	attach         bool
	status         string
	imgCache       map[string]string

	// configuración
	inSettings bool
	setSel     int // 0 = color, 1 = idioma
}

func newModel() model {
	loadConfig()

	pw := textinput.New()
	pw.EchoMode = textinput.EchoPassword
	pw.EchoCharacter = '•'
	pw.Prompt = "› "
	pw.Width = 32
	pw.Focus()

	in := textinput.New()
	in.Prompt = ""
	in.Focus()

	se := textinput.New()
	se.Prompt = "/ "

	return model{
		st:       stLogin,
		creating: !saltExists(),
		pwInput:  pw,
		input:    in,
		search:   se,
		unread:   map[string]int{},
		imgCache: map[string]string{},
	}
}

func (m model) Init() tea.Cmd { return textinput.Blink }

// ---------- layout ----------

func (m model) leftW() int {
	w := m.w * 3 / 10
	if w < 34 {
		w = 34
	}
	if w > 46 {
		w = 46
	}
	if w > m.w/2 {
		w = m.w / 2
	}
	return w
}
func (m model) rightW() int { return m.w - m.leftW() }
func (m model) msgH() int   { return max(3, m.h-18) }

// vis devuelve los chats visibles según la pestaña y el buscador.
func (m model) vis() []chatItem {
	q := strings.ToLower(strings.TrimSpace(m.search.Value()))
	var out []chatItem
	for _, c := range m.chats {
		switch m.tab {
		case 0:
			if c.TS.IsZero() {
				continue
			}
		case 1:
			if !c.Group {
				continue
			}
		case 2:
			if c.Group {
				continue
			}
		}
		if q != "" && !strings.Contains(strings.ToLower(c.Name), q) {
			continue
		}
		out = append(out, c)
	}
	return out
}

// ---------- Update ----------

func (m model) quit() (tea.Model, tea.Cmd) {
	cleanupTmp()
	if m.app != nil {
		m.app.client.Disconnect()
	}
	return m, tea.Quit
}

func (m model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.w, m.h = msg.Width, msg.Height
		return m, nil

	case tea.MouseMsg:
		if m.st == stMain && !m.inSettings && msg.Action == tea.MouseActionPress {
			switch msg.Button {
			case tea.MouseButtonWheelUp:
				if m.focus == fList {
					m.sel = max(0, m.sel-1)
				} else if m.focus == fChat && m.cur != "" {
					m.scrollBy(3)
				}
			case tea.MouseButtonWheelDown:
				if m.focus == fList {
					m.sel = min(max(0, len(m.vis())-1), m.sel+1)
				} else if m.focus == fChat && m.cur != "" {
					m.scrollBy(-3)
				}
			}
		}
		return m, nil

	case tea.KeyMsg:
		if msg.String() == "ctrl+c" {
			return m.quit()
		}
		switch m.st {
		case stLogin:
			return m.updateLogin(msg)
		case stMain:
			return m.updateMain(msg)
		}
		return m, nil

	case unlockedMsg:
		m.app = msg.app
		m.st = stConnecting
		return m, connectCmd(m.app)

	case unlockErrMsg:
		m.st = stLogin
		m.err = msg.err.Error()
		m.creating = !saltExists()
		m.step = 0
		m.pw1 = ""
		m.pwInput.SetValue("")
		return m, nil

	case qrMsg:
		m.st = stQR
		m.qr = renderQR(string(msg))
		return m, nil

	case connectedMsg:
		m.online = true
		if m.st == stWelcome || m.st == stMain || m.app == nil {
			return m, nil
		}
		m.st = stWelcome
		return m, tea.Batch(
			loadNamesCmd(m.app),
			tea.Tick(2500*time.Millisecond, func(time.Time) tea.Msg { return welcomeDoneMsg{} }),
		)

	case connStateMsg:
		m.online = msg.online
		return m, nil

	case welcomeDoneMsg:
		m.st = stMain
		m.refreshChats()
		// Al entrar, primero se elige un chat; no se puede escribir hasta abrirlo.
		m.focus = fList
		m.input.Blur()
		return m, tickCmd()

	case tickMsg:
		return m, tickCmd()

	case avatarMsg:
		return m, nil // basta con volver a pintar

	case refreshMsg:
		if m.st == stMain {
			m.refreshChats()
			if m.cur != "" {
				m.msgs = loadMsgs(m.app.db, m.cur, 60)
			}
		}
		return m, nil

	case newMsg:
		if m.st != stMain {
			return m, nil
		}
		if msg.m.Chat == m.cur {
			m.msgs = append(m.msgs, msg.m)
		} else if !msg.m.FromMe {
			m.unread[msg.m.Chat]++
		}
		m.status = ""
		m.refreshChats()
		return m, nil

	case errMsg:
		m.status = msg.err.Error()
		return m, nil

	case fatalMsg:
		m.st = stFatal
		m.fatal = string(msg)
		return m, nil
	}

	// parpadeo del cursor, etc.
	var cmd tea.Cmd
	switch {
	case m.st == stMain && m.focus == fSearch:
		m.search, cmd = m.search.Update(msg)
	case m.st == stMain:
		m.input, cmd = m.input.Update(msg)
	default:
		m.pwInput, cmd = m.pwInput.Update(msg)
	}
	return m, cmd
}

func (m model) updateLogin(k tea.KeyMsg) (tea.Model, tea.Cmd) {
	if m.st == stUnlocking {
		return m, nil // ya está descifrando: ignorar teclas (evita lanzar dos desbloqueos a la vez)
	}
	switch k.String() {
	case "tab": // mostrar / ocultar la contraseña
		if m.pwInput.EchoMode == textinput.EchoPassword {
			m.pwInput.EchoMode = textinput.EchoNormal
		} else {
			m.pwInput.EchoMode = textinput.EchoPassword
		}
		return m, nil
	case "enter":
		// continúa abajo
	default:
		m.err = ""
		var cmd tea.Cmd
		m.pwInput, cmd = m.pwInput.Update(k)
		return m, cmd
	}
	pw := m.pwInput.Value()
	if pw == "" {
		return m, nil
	}
	if m.creating {
		if m.step == 0 {
			if len(pw) < 8 {
				m.err = T("min8")
				return m, nil
			}
			m.pw1 = pw
			m.step = 1
			m.err = ""
			m.pwInput.SetValue("")
			return m, nil
		}
		if pw != m.pw1 {
			m.err = T("mismatch")
			m.step = 0
			m.pw1 = ""
			m.pwInput.SetValue("")
			return m, nil
		}
	}
	m.st = stUnlocking
	m.err = ""
	return m, unlockCmd(pw, m.creating)
}

func (m *model) refreshChats() {
	m.chats = m.app.chatList()
	if m.cur != "" {
		found := false
		for _, c := range m.chats {
			if c.JID == m.cur {
				found = true
				break
			}
		}
		if !found { // p. ej. un chat LID que acaba de fusionarse con su número
			m.cur = ""
			m.msgs = nil
		}
	}
	m.sel = 0
	for i, c := range m.vis() {
		if c.JID == m.cur {
			m.sel = i
			break
		}
	}
	// Fotos de perfil: primero las de la pestaña visible, luego el resto.
	var ids []string
	for _, c := range m.vis() {
		ids = append(ids, c.JID)
	}
	for _, c := range m.chats {
		ids = append(ids, c.JID)
	}
	m.app.queueAvatars(ids)
}

func (m *model) openChat(i int) {
	v := m.vis()
	if i < 0 || i >= len(v) {
		return
	}
	m.sel = i
	m.cur = v[i].JID
	m.msgs = loadMsgs(m.app.db, m.cur, 60)
	m.scroll = 0
	m.unread[m.cur] = 0
	m.status = ""
}

func (m *model) toChatFocus() {
	m.focus = fChat
	m.search.Blur()
	m.input.Focus()
}

func (m *model) scrollBy(d int) {
	lines := len(m.renderMsgs())
	m.scroll = max(0, min(m.scroll+d, max(0, lines-m.msgH())))
}

func (m model) lastImage() []byte {
	for i := len(m.msgs) - 1; i >= 0; i-- {
		x := m.msgs[i]
		if (x.Kind == "image" || x.Kind == "sticker") && len(x.Media) > 0 {
			return x.Media
		}
	}
	return nil
}

// toggleZone alterna entre la zona de menú (Chats, Grupos, Contactos,
// Configuración, Salir) y la zona de conversación/configuración.
func (m model) toggleZone() model {
	if m.focus == fMenu {
		if m.inSettings {
			m.focus = fSettings
		} else if m.menuFromList {
			m.focus = fList
			m.input.Blur()
		} else {
			m.toChatFocus()
		}
		return m
	}
	m.menuFromList = m.focus == fList
	m.search.Blur()
	m.input.Blur()
	m.focus = fMenu
	m.menuSel = m.tab
	if m.inSettings {
		m.menuSel = 3
	}
	return m
}

func (m model) updateMain(k tea.KeyMsg) (tea.Model, tea.Cmd) {
	if k.String() == "tab" {
		return m.toggleZone(), nil
	}
	if !m.inSettings && m.cur != "" {
		switch k.String() {
		case "ctrl+e": // abrir la última imagen del chat en el visor del sistema
			if data := m.lastImage(); len(data) == 0 {
				m.status = T("err_no_image")
			} else if err := openExternal(data); err != nil {
				m.status = err.Error()
			} else {
				m.status = ""
			}
			return m, nil
		case "ctrl+p": // abrir la foto de perfil a tamaño completo
			if data := m.app.avatarData(m.cur); len(data) == 0 {
				m.status = T("err_no_avatar")
			} else if err := openExternal(data); err != nil {
				m.status = err.Error()
			} else {
				m.status = ""
			}
			return m, nil
		}
	}
	switch m.focus {
	case fMenu:
		return m.updateMenu(k)
	case fSearch:
		return m.updateSearch(k)
	case fSettings:
		return m.updateSettings(k)
	case fList:
		switch k.String() {
		case "up":
			m.sel = max(0, m.sel-1)
		case "down":
			m.sel = min(max(0, len(m.vis())-1), m.sel+1)
		case "enter":
			m.openChat(m.sel)
			if m.cur != "" {
				m.toChatFocus()
			}
		case "esc":
			// ESC mantiene el foco en la lista de la pestaña actual.
			m.search.Blur()
			m.input.Blur()
		}
		return m, nil
	}

	switch k.String() {
	case "up":
		// Dentro de una conversación, las flechas desplazan los mensajes;
		// nunca cambian el chat seleccionado en la lista lateral.
		m.scrollBy(3)
		return m, nil
	case "down":
		m.scrollBy(-3)
		return m, nil
	case "pgup":
		lines := len(m.renderMsgs())
		m.scroll = min(m.scroll+m.msgH()/2, max(0, lines-m.msgH()))
		return m, nil
	case "pgdown":
		m.scroll = max(0, m.scroll-m.msgH()/2)
		return m, nil
	case "ctrl+o":
		m.attach = !m.attach
		m.input.SetValue("")
		return m, nil
	case "esc":
		if m.attach {
			m.attach = false
			m.input.SetValue("")
			return m, nil
		}
		m.focus = fList
		m.input.Blur()
		return m, nil
	case "/":
		if m.input.Value() == "" && !m.attach {
			m.searchFromList = false
			m.focus = fSearch
			m.input.Blur()
			m.search.Focus()
			return m, nil
		}
	case "enter":
		v := strings.TrimSpace(m.input.Value())
		if v == "" || m.cur == "" {
			return m, nil
		}
		m.input.SetValue("")
		m.scroll = 0
		if m.attach {
			m.attach = false
			m.status = T("sending_img")
			return m, sendImageCmd(m.app, m.cur, strings.Trim(v, "\"'"))
		}
		return m, sendTextCmd(m.app, m.cur, v)
	}
	var cmd tea.Cmd
	m.input, cmd = m.input.Update(k)
	return m, cmd
}

func (m model) updateMenu(k tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch k.String() {
	case "up":
		if m.menuSel > 0 {
			m.menuSel--
		}
	case "down":
		if m.menuSel < 4 {
			m.menuSel++
		}
	case "esc":
		m = m.toggleZone()
	case "/":
		m.searchFromList = m.menuFromList
		m.focus = fSearch
		m.input.Blur()
		m.search.Focus()
	case "enter":
		switch m.menuSel {
		case 0, 1, 2:
			m.tab = m.menuSel
			m.inSettings = false
			m.focus = fList
			m.input.Blur()
			m.search.Blur()
			m.sel = 0
			m.cur = ""
			m.msgs = nil
			m.scroll = 0
		case 3:
			m.inSettings = true
			m.focus = fSettings
			m.input.Blur()
			m.search.Blur()
		case 4:
			return m.quit()
		}
	}
	return m, nil
}

func (m model) updateSettings(k tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch k.String() {
	case "up":
		if m.setSel > 0 {
			m.setSel--
		}
	case "down":
		if m.setSel < 1 {
			m.setSel++
		}
	case "left":
		m.changeSetting(-1)
	case "right", "enter", " ":
		m.changeSetting(1)
	case "esc":
		m.inSettings = false
		if m.menuFromList {
			m.focus = fList
			m.input.Blur()
		} else {
			m.toChatFocus()
		}
	}
	return m, nil
}

func (m *model) changeSetting(d int) {
	if m.setSel == 0 {
		n := len(presets)
		cfg.Theme = ((cfg.Theme+d)%n + n) % n
		applyTheme(cfg.Theme)
	} else {
		if cfg.Lang == "en" {
			cfg.Lang = "es"
		} else {
			cfg.Lang = "en"
		}
	}
	saveConfig()
	if m.app != nil {
		m.refreshChats() // las vistas previas ("Tú: ", "[Imagen]") dependen del idioma
	}
}

func (m model) updateSearch(k tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch k.String() {
	case "esc":
		m.search.SetValue("")
		m.refreshChats()
		if m.searchFromList {
			m.focus = fList
			m.input.Blur()
		} else {
			m.toChatFocus()
		}
		return m, nil
	case "enter":
		m.search.SetValue("")
		m.refreshChats()
		if m.searchFromList {
			m.focus = fList
			m.input.Blur()
		} else {
			m.toChatFocus()
		}
		return m, nil
	case "up":
		m.sel = max(0, m.sel-1)
		return m, nil
	case "down":
		m.sel = min(max(0, len(m.vis())-1), m.sel+1)
		return m, nil
	}
	var cmd tea.Cmd
	m.search, cmd = m.search.Update(k)
	m.sel = 0
	return m, cmd
}

// ---------- utilidades de estilo ----------

func dim(s string) string { return lipgloss.NewStyle().Foreground(cDim).Render(s) }

func (m model) center(s string) string {
	return lipgloss.Place(m.w, m.h, lipgloss.Center, lipgloss.Center, s)
}

func gradient(s string, cols []string) string {
	lines := strings.Split(strings.TrimRight(s, "\n"), "\n")
	w := 0
	for _, l := range lines {
		w = max(w, lipgloss.Width(l))
	}
	for i, l := range lines {
		l += strings.Repeat(" ", w-lipgloss.Width(l))
		c := cols[i*len(cols)/len(lines)]
		lines[i] = lipgloss.NewStyle().Foreground(lipgloss.Color(c)).Render(l)
	}
	return strings.Join(lines, "\n")
}

func renderQR(code string) string {
	var b bytes.Buffer
	qrterminal.GenerateHalfBlock(code, qrterminal.L, &b)
	return b.String()
}

func avatarColor(s string) lipgloss.Color {
	h := 0
	for _, r := range s {
		h = h*31 + int(r)
	}
	if h < 0 {
		h = -h
	}
	return avPal[h%len(avPal)]
}

func avatarLetter(s string) string {
	for _, r := range s {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			return strings.ToUpper(string(r))
		}
	}
	return "#"
}

func colorFor(s string) lipgloss.Color {
	pal := []string{"#d946ef", "#60a5fa", "#34d399", "#fbbf24", "#f472b6", "#a78bfa"}
	h := 0
	for _, r := range s {
		h = h*31 + int(r)
	}
	if h < 0 {
		h = -h
	}
	return lipgloss.Color(pal[h%len(pal)])
}

func sameDay(a, b time.Time) bool {
	y1, m1, d1 := a.Date()
	y2, m2, d2 := b.Date()
	return y1 == y2 && m1 == m2 && d1 == d2
}

func shortTime(t time.Time) string {
	now := time.Now()
	switch {
	case sameDay(t, now):
		return t.Format("15:04")
	case sameDay(t, now.AddDate(0, 0, -1)):
		return T("yesterday")
	}
	return t.Format("02/01/06")
}

func dayLabel(t time.Time) string {
	now := time.Now()
	switch {
	case sameDay(t, now):
		return T("today")
	case sameDay(t, now.AddDate(0, 0, -1)):
		return T("yesterday")
	}
	return t.Format("02/01/2006")
}

// ---------- View ----------

func (m model) View() string {
	if m.w == 0 || m.h == 0 {
		return ""
	}
	switch m.st {
	case stLogin, stUnlocking:
		return m.viewLogin()
	case stQR:
		return m.viewQR()
	case stConnecting:
		return m.center(lipgloss.JoinVertical(lipgloss.Center,
			gradient(figure.NewFigure("WaCLI", "slant", true).String(), violets), "", dim(T("connecting"))))
	case stWelcome:
		return m.viewWelcome()
	case stFatal:
		return m.center(lipgloss.JoinVertical(lipgloss.Center,
			lipgloss.NewStyle().Foreground(cWarn).Bold(true).Render(m.fatal), "", dim(T("quit_hint"))))
	}
	return m.viewMain()
}

func (m model) viewLogin() string {
	title := gradient(figure.NewFigure("WaCLI", "slant", true).String(), violets)

	prompt := T("pw_enter")
	if m.creating {
		prompt = T("pw_create")
		if m.step == 1 {
			prompt = T("pw_repeat")
		}
	}
	var middle string
	if m.st == stUnlocking {
		middle = lipgloss.NewStyle().Foreground(cMagenta).Render(T("decrypting"))
	} else {
		middle = m.pwInput.View()
	}
	errLine := " "
	if m.err != "" {
		errLine = lipgloss.NewStyle().Foreground(cWarn).Render(m.err)
	}
	body := lipgloss.JoinVertical(lipgloss.Center,
		title, "",
		lipgloss.NewStyle().Foreground(cText).Bold(true).Render(prompt), "",
		middle, "",
		errLine,
		dim(T("login_hint")),
	)
	box := lipgloss.NewStyle().
		Border(lipgloss.RoundedBorder()).
		BorderForeground(cBorder).
		Padding(1, 5).
		Render(body)
	return m.center(box)
}

func (m model) viewQR() string {
	head := lipgloss.NewStyle().Bold(true).Foreground(cMagenta).Render(T("link_title"))
	hint := dim(T("link_hint"))
	return m.center(lipgloss.JoinVertical(lipgloss.Center,
		head, "", strings.TrimRight(m.qr, "\n"), "", hint))
}

func (m model) viewWelcome() string {
	art := gradient(figure.NewFigure("Welcome", "slant", true).String(), violets)
	parts := []string{art, ""}
	if m.app != nil && m.app.client.Store.PushName != "" {
		parts = append(parts, lipgloss.NewStyle().Bold(true).Foreground(cText).Render(m.app.client.Store.PushName))
	}
	parts = append(parts, dim(T("connected_load")))
	return m.center(lipgloss.JoinVertical(lipgloss.Center, parts...))
}

func (m model) viewMain() string {
	if m.w < 80 || m.h < 24 {
		return m.center(dim(T("too_small")))
	}
	bodyH := m.h - 8
	lw := m.leftW()
	body := lipgloss.JoinHorizontal(lipgloss.Top, m.viewLeft(lw, bodyH), m.viewRight(m.w-lw, bodyH))
	return lipgloss.JoinVertical(lipgloss.Left, m.viewTop(), body, m.viewFooter())
}

// viewTop: cabecera de 3 líneas con columnas de ancho fijo. Todo se trunca al
// ancho disponible para que nunca haga salto de línea (eso es lo que
// descuadraba el header con nombres largos o terminales estrechas).
func (m model) viewTop() string {
	iw := m.w - 4
	logo := lipgloss.NewStyle().Foreground(cMagenta).Bold(true).Render("╭────╮\n│ WA │\n╰────╯")

	stTxt, stCol := T("online"), cPurple
	if !m.online {
		stTxt, stCol = T("offline"), cWarn
	}
	who := "v1.0.0"
	if m.app != nil && m.app.client.Store.PushName != "" {
		who = m.app.client.Store.PushName + " | v1.0.0"
	}
	rw := max(lipgloss.Width(stTxt), min(lipgloss.Width(who), iw/3))
	who = ansi.Truncate(who, rw, "…")
	rs := lipgloss.NewStyle().Width(rw).Align(lipgloss.Right)
	right := lipgloss.JoinVertical(lipgloss.Left,
		rs.Foreground(stCol).Bold(true).Render(stTxt),
		rs.Foreground(cLavender).Render(who),
		rs.Render(""))

	lw := iw - rw - 1
	tw := max(1, lw-6-3)
	title := lipgloss.JoinVertical(lipgloss.Left,
		lipgloss.NewStyle().Foreground(cMagenta).Bold(true).Render(ansi.Truncate("WhatsApp CLI", tw, "…")),
		lipgloss.NewStyle().Foreground(cText).Render(ansi.Truncate(T("tagline"), tw, "…")),
		"")
	left := lipgloss.NewStyle().Width(lw).Render(lipgloss.JoinHorizontal(lipgloss.Top, logo, "   ", title))

	row := lipgloss.JoinHorizontal(lipgloss.Top, left, " ", right)
	return lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).BorderForeground(cBorder).
		Padding(0, 1).Width(m.w - 2).Render(row)
}

func (m model) viewFooter() string {
	iw := m.w - 4
	hints := [][2]string{
		{"↑↓", T("h_nav")}, {"Tab", T("h_zone")}, {"/", T("h_search")},
		{"^O", T("h_send")}, {"^E", T("h_open")}, {"^P", T("h_photo")}, {"^C", T("h_quit")},
	}
	clock := lipgloss.NewStyle().Foreground(cMagenta).Bold(true).Render(time.Now().Format("15:04"))
	avail := max(1, iw-lipgloss.Width(clock)-1)
	left := ""
	// Añadimos atajos mientras quepan, para no cortar ninguno a medias.
	for _, hn := range hints {
		chip := lipgloss.NewStyle().Foreground(cLavender).Background(cChip).Padding(0, 1).Render(hn[0])
		part := chip + " " + lipgloss.NewStyle().Foreground(cText).Render(hn[1])
		cand := part
		if left != "" {
			cand = left + " " + part
		}
		if lipgloss.Width(cand) > avail {
			break
		}
		left = cand
	}
	gap := max(1, iw-lipgloss.Width(left)-lipgloss.Width(clock))
	return lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).BorderForeground(cBorder).
		Padding(0, 1).Width(m.w - 2).Render(left + strings.Repeat(" ", gap) + clock)
}

// textLine: texto a la izquierda (truncado) y un texto corto a la derecha.
func textLine(total int, left, right string, fgL, fgR, bg lipgloss.TerminalColor, bold bool) string {
	rw := lipgloss.Width(right)
	gap := 0
	if rw > 0 {
		gap = 1
	}
	lw := total - rw - gap
	if lw < 1 {
		lw = 1
	}
	left = ansi.Truncate(left, lw, "…")
	l := lipgloss.NewStyle().Background(bg).Foreground(fgL).Bold(bold).Width(lw).Render(left)
	if rw == 0 {
		return l
	}
	g := lipgloss.NewStyle().Background(bg).Render(" ")
	r := lipgloss.NewStyle().Background(bg).Foreground(fgR).Bold(true).Render(right)
	return l + g + r
}

// avSize: tamaño del avatar en la lista según la altura de la terminal.
func (m model) avSize() (cols, rows int) {
	if m.h >= 34 {
		return 6, 3
	}
	return 4, 2
}

// rowH: alto de cada fila de chat (con una línea de separación si el avatar es grande).
func (m model) rowH() int {
	if _, r := m.avSize(); r == 3 {
		return 4
	}
	return 2
}

// avatarBlock devuelve rows líneas de exactamente cols celdas: la foto de
// perfil si existe, o un recuadro de color con la inicial.
func (m model) avatarBlock(jid, name string, cols, rows int, selected bool) []string {
	if m.app != nil {
		if data := m.app.avatarData(jid); len(data) > 0 {
			key := fmt.Sprintf("av|%s|%d|%d|%d", jid, cols, rows, len(data))
			s, ok := m.imgCache[key]
			if !ok {
				var err error
				if s, err = renderAvatar(data, cols, rows); err != nil {
					s = ""
				}
				m.imgCache[key] = s
			}
			if s != "" {
				if ls := strings.Split(s, "\n"); len(ls) == rows {
					return ls
				}
			}
		}
	}
	bg := avatarColor(name)
	var bgc lipgloss.TerminalColor = bg
	if selected {
		bgc = cAvDark
	}
	st := lipgloss.NewStyle().Background(bgc).Foreground(cText).Bold(true)
	lines := make([]string, rows)
	for i := range lines {
		lines[i] = st.Render(strings.Repeat(" ", cols))
	}
	pad := (cols - 1) / 2
	lines[rows/2] = st.Render(strings.Repeat(" ", pad) + avatarLetter(name) + strings.Repeat(" ", cols-pad-1))
	return lines
}

func (m model) chatRow(c chatItem, iw int, selected bool) string {
	var bg lipgloss.TerminalColor = lipgloss.NoColor{}
	var fgName, fgSub, fgTime, fgBadge lipgloss.TerminalColor = cText, cDim, cDim, cMagenta
	if selected {
		bg = cSelBg
		fgName, fgSub, fgTime, fgBadge = cDark, cDark, cDark, cDark
	}
	avC, avR := m.avSize()
	av := m.avatarBlock(c.JID, c.Name, avC, avR, selected)
	sp := lipgloss.NewStyle().Background(bg).Render(" ")
	tw := iw - avC - 3

	t := ""
	if !c.TS.IsZero() {
		t = shortTime(c.TS)
	}
	badge := ""
	if n := m.unread[c.JID]; n > 0 {
		badge = fmt.Sprintf("%d", n)
	}

	out := make([]string, 0, avR+1)
	for i := 0; i < avR; i++ {
		var txt string
		switch i {
		case 0:
			txt = textLine(tw, c.Name, t, fgName, fgTime, bg, true)
		case 1:
			txt = textLine(tw, c.Last, badge, fgSub, fgBadge, bg, false)
		default:
			txt = lipgloss.NewStyle().Background(bg).Width(tw).Render("")
		}
		out = append(out, sp+av[i]+sp+txt+sp)
	}
	if m.rowH() > avR {
		out = append(out, strings.Repeat(" ", iw))
	}
	return strings.Join(out, "\n")
}

func (m model) viewLeft(w, h int) string {
	iw, ih := w-2, h-2
	vis := m.vis()

	nChats, nGroups := 0, 0
	for _, c := range m.chats {
		if !c.TS.IsZero() {
			nChats++
		}
		if c.Group {
			nGroups++
		}
	}
	items := []struct{ icon, label string }{
		{"◧", fmt.Sprintf(T("m_chats"), nChats)},
		{"◫", fmt.Sprintf(T("m_groups"), nGroups)},
		{"●", T("m_contacts")},
		{"✱", T("m_settings")},
		{"×", T("m_quit")},
	}
	active := m.tab
	if m.inSettings {
		active = 3
	}
	var lines []string
	for i, it := range items {
		st := lipgloss.NewStyle().Width(iw)
		prefix := " "
		switch {
		case m.focus == fMenu && i == m.menuSel:
			st = st.Background(cSelBg).Foreground(cDark).Bold(true)
		case m.focus != fMenu && i == active && i < 4:
			st = st.Foreground(cPurple).Bold(true)
			prefix = "›"
		default:
			st = st.Foreground(cText)
		}
		lines = append(lines, st.Render(ansi.Truncate(prefix+it.icon+"  "+it.label, iw, "")))
	}
	lines = append(lines, lipgloss.NewStyle().Foreground(cBorder).Render(strings.Repeat("─", iw)))

	in := m.search
	in.Placeholder = T("ph_search")
	in.Width = max(5, iw-7)
	sb := cBorder
	if m.focus == fSearch {
		sb = cPurple
	}
	box := lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).BorderForeground(sb).
		Width(iw-2).Padding(0, 1).Render(in.View())
	lines = append(lines, strings.Split(box, "\n")...)

	rh := m.rowH()
	visible := max(1, (ih-len(lines))/rh)
	top := 0
	if m.sel >= visible {
		top = m.sel - visible + 1
	}
	for i := top; i < len(vis) && i < top+visible; i++ {
		lines = append(lines, strings.Split(m.chatRow(vis[i], iw, i == m.sel && m.focus != fMenu), "\n")...)
	}
	if len(vis) == 0 {
		lines = append(lines, dim(T("no_results")))
	}
	bc := cBorder
	if m.focus == fMenu || m.focus == fList {
		bc = cPurple // menú o selector de chats activo
	}
	return lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).BorderForeground(bc).
		Width(iw).Height(ih).MaxHeight(ih + 2).Render(strings.Join(lines, "\n"))
}

func (m model) viewSettings(iw, ih int) string {
	focused := m.focus == fSettings
	label := func(i int, txt string) string {
		if focused && m.setSel == i {
			return lipgloss.NewStyle().Foreground(cPurple).Bold(true).Render("▸ " + txt)
		}
		return lipgloss.NewStyle().Foreground(cText).Render("  " + txt)
	}
	chip := func(txt string, on bool) string {
		if on {
			return lipgloss.NewStyle().Background(cSelBg).Foreground(cDark).Bold(true).Padding(0, 1).Render(txt)
		}
		return lipgloss.NewStyle().Foreground(cDim).Padding(0, 1).Render(txt)
	}

	var sw []string
	for i, p := range presets {
		blk := lipgloss.NewStyle().Foreground(hsl(p.hue, .80, .62)).Render("██")
		if i == cfg.Theme {
			br := lipgloss.NewStyle().Foreground(cText).Bold(true)
			sw = append(sw, br.Render("[")+blk+br.Render("]"))
		} else {
			sw = append(sw, " "+blk+" ")
		}
	}
	colorName := lipgloss.NewStyle().Foreground(cLavender).Bold(true).Render(T("c_" + presets[cfg.Theme].key))

	content := lipgloss.JoinVertical(lipgloss.Left,
		"",
		"  "+lipgloss.NewStyle().Foreground(cMagenta).Bold(true).Render("✱ "+T("settings")),
		"",
		label(0, T("s_color"))+"   "+colorName,
		"    "+strings.Join(sw, ""),
		"",
		label(1, T("s_lang"))+"   "+chip("English", cfg.Lang == "en")+" "+chip("Español", cfg.Lang == "es"),
		"",
		"",
		"  "+dim(ansi.Truncate(T("s_hint"), max(5, iw-4), "…")),
	)
	bc := cBorder
	if focused {
		bc = cPurple
	}
	return lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).BorderForeground(bc).
		Width(iw).Height(ih).MaxHeight(ih + 2).Render(content)
}

func (m model) viewRight(w, h int) string {
	iw, ih := w-2, h-2
	if m.inSettings {
		return m.viewSettings(iw, ih)
	}
	sep := lipgloss.NewStyle().Foreground(cBorder).Render(strings.Repeat("─", iw))

	title, sub := T("select_chat"), ""
	if m.cur != "" {
		title = m.app.nameStr(m.cur)
		switch {
		case strings.HasSuffix(m.cur, "@g.us"):
			sub = T("group")
		case strings.HasSuffix(m.cur, "@s.whatsapp.net"):
			sub = "+" + strings.TrimSuffix(m.cur, "@s.whatsapp.net")
		}
	}
	hint := dim(T("hint_img"))
	nameW := max(5, iw-6-3-lipgloss.Width(hint)-2)
	subR := dim(ansi.Truncate(sub, nameW, "…"))
	if m.status != "" {
		subR = lipgloss.NewStyle().Foreground(cWarn).Render(ansi.Truncate(m.status, nameW, "…"))
	}
	av := strings.Join(m.avatarBlock(m.cur, title, 6, 3, false), "\n")
	if m.cur == "" {
		av = strings.Join(m.avatarBlock("", "?", 6, 3, false), "\n")
	}
	nameR := lipgloss.NewStyle().Foreground(cLavender).Bold(true).Render(ansi.Truncate(title, nameW, "…"))
	tb := lipgloss.JoinVertical(lipgloss.Left, "", nameR, subR)
	left := lipgloss.JoinHorizontal(lipgloss.Top, " ", av, "  ", tb)
	gap := max(1, iw-lipgloss.Width(left)-lipgloss.Width(hint))
	hdr := lipgloss.JoinHorizontal(lipgloss.Top, left, strings.Repeat(" ", gap), hint)

	mh := max(1, ih-8)
	var area string
	if m.cur == "" {
		logo := gradient(figure.NewFigure("WaCLI", "slant", true).String(), violets)
		area = lipgloss.Place(iw, mh, lipgloss.Center, lipgloss.Center,
			lipgloss.JoinVertical(lipgloss.Center, logo, "", dim(T("pick_chat"))))
	} else {
		lines := m.renderMsgs()
		end := max(0, len(lines)-m.scroll)
		start := max(0, end-mh)
		vis := lines[start:end]
		out := make([]string, 0, mh)
		for i := 0; i < mh-len(vis); i++ {
			out = append(out, "")
		}
		out = append(out, vis...)
		area = strings.Join(out, "\n")
	}

	in := m.input
	in.Prompt = ""
	in.Placeholder = T("ph_msg")
	in.Width = max(5, iw-10)
	bc := cPurple
	if m.attach {
		in.Prompt = T("attach_prompt")
		in.Placeholder = T("attach_ph")
		in.Width = max(5, iw-10-lipgloss.Width(in.Prompt))
		bc = cAmber
	}
	box := lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).BorderForeground(bc).
		Width(iw-7).Padding(0, 1).Render(in.View())
	row := lipgloss.JoinHorizontal(lipgloss.Center,
		lipgloss.NewStyle().Foreground(cText).Render("> "),
		box,
		lipgloss.NewStyle().Foreground(cMagenta).Bold(true).Render(" ➤ "))

	content := lipgloss.JoinVertical(lipgloss.Left, hdr, sep, area, sep, row)
	return lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).BorderForeground(cBorder).
		Width(iw).Height(ih).MaxHeight(ih + 2).Render(content)
}

// ---------- conversación ----------

func (m model) renderMsgs() []string {
	w := m.rightW() - 4
	maxB := min(w*7/10, 70)
	if maxB < 24 {
		maxB = max(12, w)
	}
	wideB := max(maxB, w-2) // las imágenes pueden ocupar todo el ancho
	var lines []string
	last := ""
	for _, x := range m.msgs {
		if d := dayLabel(x.TS); d != last {
			last = d
			chip := lipgloss.NewStyle().Background(cChip).Foreground(cLavender).Padding(0, 1).Render(d)
			lines = append(lines, strings.Split(lipgloss.PlaceHorizontal(w, lipgloss.Center, chip), "\n")...)
			lines = append(lines, "")
		}
		pos := lipgloss.Left
		if x.FromMe {
			pos = lipgloss.Right
		}
		mb := maxB
		if (x.Kind == "image" || x.Kind == "sticker") && len(x.Media) > 0 {
			mb = wideB
		}
		lines = append(lines, strings.Split(lipgloss.PlaceHorizontal(w, pos, m.bubble(x, mb)), "\n")...)
		lines = append(lines, "")
	}
	for i := range lines {
		lines[i] = " " + lines[i]
	}
	return lines
}

func (m model) imageStr(x Msg, cols, rows int) string {
	key := fmt.Sprintf("%s/%s/%d/%d", x.Chat, x.ID, cols, rows)
	if s, ok := m.imgCache[key]; ok {
		return s
	}
	s, err := renderImage(x.Media, cols, rows)
	if err != nil {
		s = ""
	}
	m.imgCache[key] = s
	return s
}

func (m model) bubble(x Msg, maxB int) string {
	inner := maxB - 4
	meta := x.TS.Format("15:04")
	if x.FromMe {
		meta += " ✓"
	}
	mw := lipgloss.Width(meta)

	metaStyle := lipgloss.NewStyle().Foreground(cDim).Background(cRecvBg)
	if x.FromMe {
		metaStyle = lipgloss.NewStyle().Foreground(cMagenta)
	}
	metaSt := func(s string) string { return metaStyle.Render(s) }

	var lines []string
	if strings.HasSuffix(m.cur, "@g.us") && !x.FromMe {
		lines = append(lines, lipgloss.NewStyle().Foreground(colorFor(x.Sender)).Background(cRecvBg).Bold(true).
			Render(ansi.Truncate(m.app.nameStr(x.Sender), inner, "…")))
	}

	hasImg := false
	switch x.Kind {
	case "image", "sticker":
		if len(x.Media) > 0 {
			if r := m.imageStr(x, max(4, inner-2), max(4, m.msgH()-5)); r != "" {
				lines = append(lines, strings.Split(r, "\n")...)
				hasImg = true
			}
		}
		if !hasImg {
			label := T("img")
			if x.Kind == "sticker" {
				label = T("sticker")
			}
			lines = append(lines, label)
		}
		if x.Body != "" {
			lines = append(lines, strings.Split(ansi.Wrap(x.Body, inner, ""), "\n")...)
		}
	default:
		body := x.Body
		if x.Kind == "other" {
			body = locBody(body)
		}
		lines = append(lines, strings.Split(ansi.Wrap(body, inner, ""), "\n")...)
	}

	maxW := 0
	for _, l := range lines {
		maxW = max(maxW, lipgloss.Width(l))
	}
	lastW := lipgloss.Width(lines[len(lines)-1])
	if !hasImg && lastW+2+mw <= inner {
		bw := max(maxW, lastW+2+mw)
		lines[len(lines)-1] += strings.Repeat(" ", bw-lastW-mw) + metaSt(meta)
	} else {
		bw := max(maxW, mw)
		lines = append(lines, strings.Repeat(" ", bw-mw)+metaSt(meta))
	}
	body := strings.Join(lines, "\n")

	if hasImg {
		bc := cBorder
		if x.FromMe {
			bc = cMagenta
		}
		return lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).BorderForeground(bc).Render(body)
	}
	if x.FromMe {
		return lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).BorderForeground(cMagenta).
			Foreground(cText).Padding(0, 1).Render(body)
	}
	return lipgloss.NewStyle().Background(cRecvBg).Foreground(cText).Padding(0, 1).Render(body)
}
