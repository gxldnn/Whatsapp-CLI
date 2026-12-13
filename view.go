package main

import (
	"errors"
	"net/http"
	"os"
	"os/exec"
	"runtime"
)

// Archivos temporales abiertos en el visor externo. Se borran al salir.
var tmpFiles []string

// openExternal guarda la imagen en un archivo temporal y la abre con el
// visor predeterminado del sistema (a resolución completa).
func openExternal(data []byte) error {
	if len(data) == 0 {
		return errors.New("empty image")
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
	f, err := os.CreateTemp("", "wacli-*"+ext)
	if err != nil {
		return err
	}
	name := f.Name()
	if _, err := f.Write(data); err != nil {
		f.Close()
		os.Remove(name)
		return err
	}
	f.Close()
	tmpFiles = append(tmpFiles, name)

	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "windows":
		cmd = exec.Command("rundll32", "url.dll,FileProtocolHandler", name)
	case "darwin":
		cmd = exec.Command("open", name)
	default:
		cmd = exec.Command("xdg-open", name)
	}
	return cmd.Start()
}

// cleanupTmp borra los temporales (mejor esfuerzo: en Windows no se puede
// borrar un archivo que el visor aún tiene abierto).
func cleanupTmp() {
	for _, f := range tmpFiles {
		_ = os.Remove(f)
	}
	tmpFiles = nil
}
