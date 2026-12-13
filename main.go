package main

import (
	"fmt"
	"os"

	tea "github.com/charmbracelet/bubbletea"
)

// prog se usa para enviar eventos de WhatsApp (goroutines) a la interfaz.
var prog *tea.Program

func main() {
	prog = tea.NewProgram(newModel(), tea.WithAltScreen(), tea.WithMouseCellMotion())
	if _, err := prog.Run(); err != nil {
		fmt.Println("error:", err)
		os.Exit(1)
	}
}
