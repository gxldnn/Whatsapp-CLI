package main

import (
	"encoding/json"
	"fmt"
	"math"
	"os"

	"github.com/charmbracelet/lipgloss"
)

// La configuración vive en un JSON en claro (no es sensible) para poder
// aplicar el tema y el idioma incluso en la pantalla de contraseña.
const cfgFile = "wacli.json"

type config struct {
	Theme int    `json:"theme"`
	Lang  string `json:"lang"` // "en" | "es"
	// Volumen del sonido de notificación: 0 (silencio) a 100.
	Volume int `json:"volume"`
}

var cfg = config{Theme: 0, Lang: "en", Volume: 100}

func loadConfig() {
	cfg = config{Theme: 0, Lang: "en", Volume: 100}
	if b, err := os.ReadFile(cfgFile); err == nil {
		_ = json.Unmarshal(b, &cfg)
	}
	if cfg.Theme < 0 || cfg.Theme >= len(presets) {
		cfg.Theme = 0
	}
	if cfg.Lang != "es" {
		cfg.Lang = "en"
	}
	cfg.Volume = max(0, min(100, cfg.Volume))
	applyTheme(cfg.Theme)
}

func saveConfig() {
	if b, err := json.MarshalIndent(cfg, "", "  "); err == nil {
		_ = os.WriteFile(cfgFile, b, 0o600)
	}
}

// ---------- temas ----------

type preset struct {
	key string
	hue float64
}

// El primero (azul) es el valor por defecto.
var presets = []preset{
	{"blue", 215},
	{"purple", 270},
	{"cyan", 185},
	{"green", 145},
	{"orange", 28},
	{"red", 355},
	{"pink", 325},
}

// Paleta dinámica: applyTheme la recalcula a partir de un único tono (hue).
var (
	cPurple   lipgloss.Color // color principal
	cMagenta  lipgloss.Color // acento
	cBorder   lipgloss.Color
	cSelBg    lipgloss.Color
	cAvDark   lipgloss.Color
	cRecvBg   lipgloss.Color
	cChip     lipgloss.Color
	cLavender lipgloss.Color
	cDark     lipgloss.Color
	cText     lipgloss.Color

	violets []string // degradado del logo
	avPal   []lipgloss.Color
)

// Colores fijos (no dependen del tema).
var (
	cDim   = lipgloss.Color("#9ca3af")
	cWarn  = lipgloss.Color("#f87171")
	cAmber = lipgloss.Color("#fbbf24")
)

func hsl(h, s, l float64) lipgloss.Color {
	h = math.Mod(math.Mod(h, 360)+360, 360)
	c := (1 - math.Abs(2*l-1)) * s
	x := c * (1 - math.Abs(math.Mod(h/60, 2)-1))
	m := l - c/2
	var r, g, b float64
	switch {
	case h < 60:
		r, g, b = c, x, 0
	case h < 120:
		r, g, b = x, c, 0
	case h < 180:
		r, g, b = 0, c, x
	case h < 240:
		r, g, b = 0, x, c
	case h < 300:
		r, g, b = x, 0, c
	default:
		r, g, b = c, 0, x
	}
	to := func(v float64) int { return int(math.Round((v + m) * 255)) }
	return lipgloss.Color(fmt.Sprintf("#%02x%02x%02x", to(r), to(g), to(b)))
}

func applyTheme(i int) {
	if i < 0 || i >= len(presets) {
		i = 0
	}
	h := presets[i].hue
	cPurple = hsl(h, .90, .66)
	cMagenta = hsl(h+18, .85, .62)
	cBorder = hsl(h, .70, .48)
	cSelBg = hsl(h, .80, .64)
	cAvDark = hsl(h, .65, .28)
	cRecvBg = hsl(h, .40, .13)
	cChip = hsl(h, .60, .22)
	cLavender = hsl(h, .90, .86)
	cDark = hsl(h, .50, .05)
	cText = hsl(h, .60, .97)

	violets = violets[:0]
	for k := 0; k < 6; k++ {
		violets = append(violets, string(hsl(h+float64(k)*3, .85, .86-float64(k)*.09)))
	}
	avPal = avPal[:0]
	for k := 0; k < 6; k++ {
		avPal = append(avPal, hsl(h-30+float64(k)*12, .55, .33))
	}
}

// ---------- idiomas ----------

func T(k string) string {
	if v, ok := strs[cfg.Lang][k]; ok {
		return v
	}
	if v, ok := strs["en"][k]; ok {
		return v
	}
	return k
}

var strs = map[string]map[string]string{
	"en": {
		"pw_enter":         "Enter your password",
		"pw_create":        "Create a password to encrypt your data",
		"pw_repeat":        "Repeat the password",
		"decrypting":       "Decrypting…",
		"login_hint":       "Enter: continue · Tab: show/hide · Ctrl+C: quit",
		"db_error":         "Database error: %v",
		"min8":             "At least 8 characters",
		"mismatch":         "Passwords don't match",
		"wrong_pw":         "Wrong password",
		"missing_file":     "%s is missing",
		"link_title":       "Link your device",
		"link_hint":        "WhatsApp → Settings → Linked devices → Link a device",
		"connecting":       "Connecting to WhatsApp…",
		"connected_load":   "connected · loading your chats…",
		"quit_hint":        "Ctrl+C to quit",
		"too_small":        "Make the window bigger (min 80x24)",
		"tagline":          "Connect. Chat. From your terminal.",
		"online":           "● Connected",
		"offline":          "● Disconnected",
		"m_chats":          "Chats (%d)",
		"m_groups":         "Groups (%d)",
		"m_contacts":       "Contacts",
		"m_settings":       "Settings",
		"m_quit":           "Quit",
		"ph_msg":           "Type a message...",
		"ph_search":        "Search chats...",
		"no_results":       " No results",
		"select_chat":      "Select a chat",
		"pick_chat":        "Pick a chat with ↑ ↓",
		"group":            "Group",
		"hint_img":         "Ctrl+O: send image ",
		"attach_prompt":    "Image: ",
		"attach_ph":        "file path (drag it here) · Esc cancels",
		"sending_img":      "Sending image…",
		"h_nav":            "Chats",
		"h_zone":           "Menu",
		"h_send":           "Send",
		"h_open":           "Open",
		"h_photo":          "Photo",
		"err_no_image":     "No image to open in this chat",
		"err_no_avatar":    "No profile picture",
		"h_select":         "Select",
		"h_back":           "Back",
		"h_search":         "Search",
		"h_image":          "Image",
		"h_quit":           "Quit",
		"today":            "Today",
		"yesterday":        "Yesterday",
		"you":              "You: ",
		"img":              "[Image]",
		"sticker":          "[Sticker]",
		"settings":         "Settings",
		"s_color":          "Base color",
		"s_lang":           "Language",
		"s_vol":            "Notification sound",
		"s_muted":          "Muted",
		"s_hint":           "←/→ change · ↑/↓ select · Tab menu · Esc close",
		"c_blue":           "Blue",
		"c_purple":         "Purple",
		"c_cyan":           "Cyan",
		"c_green":          "Green",
		"c_orange":         "Orange",
		"c_red":            "Red",
		"c_pink":           "Pink",
		"err_qr":           "QR: %s",
		"err_connect":      "Could not connect: %s",
		"err_qr_expired":   "The QR code expired. Close and reopen the program.",
		"err_logged_out":   "Session closed from your phone. Delete session.db and session.salt and link again.",
		"err_send":         "could not send",
		"err_read_img":     "could not read the image",
		"err_not_img":      "the file is not an image (%s)",
		"err_img_fmt":      "unsupported image format",
		"err_upload":       "error uploading the image",
		"pv_video":         "[Video]",
		"pv_audio":         "[Audio]",
		"pv_document":      "[Document]",
		"pv_contact":       "[Contact]",
		"pv_location":      "[Location]",
	},
	"es": {
		"pw_enter":         "Introduce tu contraseña",
		"pw_create":        "Crea una contraseña para cifrar tus datos",
		"pw_repeat":        "Repite la contraseña",
		"decrypting":       "Descifrando…",
		"login_hint":       "Enter: continuar · Tab: mostrar/ocultar · Ctrl+C: salir",
		"db_error":         "Error de base de datos: %v",
		"min8":             "Mínimo 8 caracteres",
		"mismatch":         "Las contraseñas no coinciden",
		"wrong_pw":         "Contraseña incorrecta",
		"missing_file":     "Falta %s",
		"link_title":       "Vincula tu dispositivo",
		"link_hint":        "WhatsApp → Ajustes → Dispositivos vinculados → Vincular un dispositivo",
		"connecting":       "Conectando con WhatsApp…",
		"connected_load":   "conectado · cargando tus chats…",
		"quit_hint":        "Ctrl+C para salir",
		"too_small":        "Agranda la ventana (mínimo 80x24)",
		"tagline":          "Conecta. Chatea. Desde tu terminal.",
		"online":           "● Conectado",
		"offline":          "● Desconectado",
		"m_chats":          "Chats (%d)",
		"m_groups":         "Grupos (%d)",
		"m_contacts":       "Contactos",
		"m_settings":       "Configuración",
		"m_quit":           "Salir",
		"ph_msg":           "Escribe un mensaje...",
		"ph_search":        "Buscar chats...",
		"no_results":       " Sin resultados",
		"select_chat":      "Selecciona un chat",
		"pick_chat":        "Elige un chat con ↑ ↓",
		"group":            "Grupo",
		"hint_img":         "Ctrl+O: enviar imagen ",
		"attach_prompt":    "Imagen: ",
		"attach_ph":        "ruta del archivo (arrástralo aquí) · Esc cancela",
		"sending_img":      "Enviando imagen…",
		"h_nav":            "Chats",
		"h_zone":           "Menú",
		"h_send":           "Enviar",
		"h_open":           "Abrir",
		"h_photo":          "Foto",
		"err_no_image":     "No hay ninguna imagen que abrir en este chat",
		"err_no_avatar":    "Sin foto de perfil",
		"h_select":         "Seleccionar",
		"h_back":           "Atrás",
		"h_search":         "Buscar",
		"h_image":          "Imagen",
		"h_quit":           "Salir",
		"today":            "Hoy",
		"yesterday":        "Ayer",
		"you":              "Tú: ",
		"img":              "[Imagen]",
		"sticker":          "[Sticker]",
		"settings":         "Configuración",
		"s_color":          "Color base",
		"s_lang":           "Idioma",
		"s_vol":            "Sonido de notificación",
		"s_muted":          "Silenciado",
		"s_hint":           "←/→ cambiar · ↑/↓ elegir · Tab menú · Esc cerrar",
		"c_blue":           "Azul",
		"c_purple":         "Morado",
		"c_cyan":           "Cian",
		"c_green":          "Verde",
		"c_orange":         "Naranja",
		"c_red":            "Rojo",
		"c_pink":           "Rosa",
		"err_qr":           "QR: %s",
		"err_connect":      "No se pudo conectar: %s",
		"err_qr_expired":   "El QR ha caducado. Cierra y vuelve a abrir el programa.",
		"err_logged_out":   "Sesión cerrada desde el móvil. Borra session.db y session.salt y vuelve a vincular.",
		"err_send":         "no se pudo enviar",
		"err_read_img":     "no se pudo leer la imagen",
		"err_not_img":      "el archivo no es una imagen (%s)",
		"err_img_fmt":      "formato de imagen no soportado",
		"err_upload":       "error al subir la imagen",
		"pv_video":         "[Vídeo]",
		"pv_audio":         "[Audio]",
		"pv_document":      "[Documento]",
		"pv_contact":       "[Contacto]",
		"pv_location":      "[Ubicación]",
	},
}
