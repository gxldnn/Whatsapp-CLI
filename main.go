package main

import (
	"fmt"
	"os"

	tea "github.com/charmbracelet/bubbletea"
)

var prog *tea.Program

// Punto de entrada del programa.
func main() {
	debugf("=== inicio del programa ===")
	prog = tea.NewProgram(newModel(), tea.WithAltScreen(), tea.WithMouseCellMotion())
	if _, err := prog.Run(); err != nil {
		fmt.Println("error:", err)
		os.Exit(1)
	}
}
