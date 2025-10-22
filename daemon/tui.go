package main

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"

	"github.com/charmbracelet/huh"
)

func main() {
	var to, message string

	form := huh.NewForm(
		huh.NewGroup(
			huh.NewInput().
				Prompt("To: ").
				Value(&to),
			huh.NewText().
				Description("Message: ").
				Value(&message),
		),
	)

	if err := form.Run(); err != nil {
		fmt.Println("Error running prompt:", err)
		os.Exit(1)
	}

	cmd := exec.Command("go", "run", "daemon.go", to)
	cmd.Stdin = bytes.NewBufferString(message)
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr

	if err := cmd.Run(); err != nil {
		fmt.Println("Error sending message:", err)
		os.Exit(1)
	}

	fmt.Println("Message sent to", to)
}
