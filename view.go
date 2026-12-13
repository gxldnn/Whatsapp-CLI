package main

import (
	"errors"
	"net/http"
	"os"
	"os/exec"
	"runtime"
)

var tmpFiles []string

// Abre una imagen en el visor del sistema.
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
	f, err := os.CreateTemp("", "whats-gocli-*"+ext)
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

// Abre una dirección en el navegador predeterminado.
func openBrowserURL(u string) error {
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "windows":
		cmd = exec.Command("rundll32", "url.dll,FileProtocolHandler", u)
	case "darwin":
		cmd = exec.Command("open", u)
	default:
		cmd = exec.Command("xdg-open", u)
	}
	return cmd.Start()
}

func cleanupTmp() {
	stopGallery()
	for _, f := range tmpFiles {
		_ = os.Remove(f)
	}
	tmpFiles = nil
}
