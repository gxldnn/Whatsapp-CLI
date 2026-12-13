package main

import (
	"bytes"
	_ "embed"
	"encoding/binary"
	"os"
	"os/exec"
	"runtime"
	"sync"
	"time"
)

//go:embed sound.wav
var notifSound []byte

var (
	soundMu    sync.Mutex
	soundLast  time.Time
	soundFiles = map[int]string{} // volumen -> archivo temporal ya generado
)

// Devuelve el WAV con el volumen aplicado (solo PCM de 16 bits).
func scaleWav(src []byte, vol int) []byte {
	out := append([]byte(nil), src...)
	i := bytes.Index(out, []byte("data"))
	if i < 0 || i+8 > len(out) || vol >= 100 {
		return out
	}
	// Curva cuadrática: el oído percibe mejor los cambios en volúmenes bajos.
	g := float64(vol) / 100
	g *= g
	pcm := out[i+8:]
	if n := int(binary.LittleEndian.Uint32(out[i+4:])); n >= 0 && n < len(pcm) {
		pcm = pcm[:n]
	}
	for j := 0; j+1 < len(pcm); j += 2 {
		v := int16(binary.LittleEndian.Uint16(pcm[j:]))
		binary.LittleEndian.PutUint16(pcm[j:], uint16(int16(float64(v)*g)))
	}
	return out
}

// Archivo temporal del sonido para el volumen actual (se crea una vez por volumen).
func soundFileFor(vol int) string {
	if p, ok := soundFiles[vol]; ok {
		return p
	}
	f, err := os.CreateTemp("", "whats-gocli-snd-*.wav")
	if err != nil {
		soundFiles[vol] = ""
		return ""
	}
	_, err = f.Write(scaleWav(notifSound, vol))
	f.Close()
	if err != nil {
		os.Remove(f.Name())
		soundFiles[vol] = ""
		return ""
	}
	soundFiles[vol] = f.Name()
	tmpFiles = append(tmpFiles, f.Name())
	return f.Name()
}

// Reproduce el sonido de notificación cuando llega un mensaje.
func playNotifSound() {
	if cfg.Volume <= 0 {
		return
	}
	// Evita que se solapen varios sonidos si llegan mensajes seguidos.
	soundMu.Lock()
	if time.Since(soundLast) < 400*time.Millisecond {
		soundMu.Unlock()
		return
	}
	soundLast = time.Now()
	soundPath := soundFileFor(cfg.Volume)
	soundMu.Unlock()
	if soundPath == "" {
		return
	}

	go func() {
		var cmd *exec.Cmd
		switch runtime.GOOS {
		case "darwin":
			cmd = exec.Command("afplay", soundPath)
		case "windows":
			cmd = exec.Command("powershell", "-NoProfile", "-Command",
				"(New-Object Media.SoundPlayer '"+soundPath+"').PlaySync()")
		default:
			for _, p := range [][]string{
				{"paplay"}, {"pw-play"}, {"aplay", "-q"},
				{"ffplay", "-nodisp", "-autoexit", "-loglevel", "quiet"},
			} {
				if path, err := exec.LookPath(p[0]); err == nil {
					cmd = exec.Command(path, append(p[1:], soundPath)...)
					break
				}
			}
		}
		if cmd != nil {
			_ = cmd.Run()
		}
	}()
}
