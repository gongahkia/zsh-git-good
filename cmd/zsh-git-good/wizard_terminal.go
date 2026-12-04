package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"slices"
	"strings"
	"sync"
	"syscall"
)

const wizardBanner = `░▀▀█░█▀▀░█░█░░░░░█▀▀░▀█▀░▀█▀░░░░░█▀▀░█▀█░█▀█░█▀▄
░▄▀░░▀▀█░█▀█░▄▄▄░█░█░░█░░░█░░▄▄▄░█░█░█░█░█░█░█░█
░▀▀▀░▀▀▀░▀░▀░░░░░▀▀▀░▀▀▀░░▀░░░░░░▀▀▀░▀▀▀░▀▀▀░▀▀░`

var errWizardCancelled = errors.New("wizard cancelled")

type wizardOption struct {
	value string
	label string
	alias string
}

type wizardTerminal struct {
	input *os.File
}

func (terminal wizardTerminal) stty(args ...string) ([]byte, error) {
	command := exec.Command("/bin/stty", args...)
	command.Stdin = terminal.input
	return command.Output()
}

func (terminal wizardTerminal) size() (rows, columns int) {
	output, err := terminal.stty("size")
	if err == nil {
		_, _ = fmt.Sscan(string(output), &rows, &columns)
	}
	if rows == 0 {
		rows = 24
	}
	if columns == 0 {
		columns = 80
	}
	return rows, columns
}

func setupBanner(rows, columns int) string {
	if columns <= 48 || rows < 8 {
		return "zsh-git-good"
	}
	return wizardBanner
}

func (wizard wizard) introduce() {
	if wizard.terminal == nil {
		return
	}
	rows, columns := wizard.terminal.size()
	fmt.Fprint(wizard.output, "\x1b[H\x1b[2J", setupBanner(rows, columns), "\n\n↑/↓ to move · Enter to select\n\n")
}

func (wizard wizard) terminalChoice(prompt, fallback string, options []wizardOption) (value string, handled bool, resultErr error) {
	if wizard.terminal == nil || len(options) == 0 {
		return "", false, nil
	}
	rows, cols := wizard.terminal.size()
	if rows < 5 || cols < 12 {
		return "", false, nil
	}
	saved, err := wizard.terminal.stty("-g")
	if err != nil {
		return "", false, nil
	}
	if _, err := wizard.terminal.stty("-icanon", "-echo", "-isig", "min", "1", "time", "0"); err != nil {
		_, _ = wizard.terminal.stty(strings.TrimSpace(string(saved)))
		return "", false, nil
	}

	var once sync.Once
	var restoreErr error
	restore := func() {
		once.Do(func() { _, restoreErr = wizard.terminal.stty(strings.TrimSpace(string(saved))) })
	}
	signals := make(chan os.Signal, 1)
	done := make(chan struct{})
	signal.Notify(signals, os.Interrupt, syscall.SIGTERM, syscall.SIGQUIT)
	go func() {
		select {
		case caught := <-signals:
			restore()
			fmt.Fprint(wizard.output, "\x1b[?25h")
			signal.Stop(signals)
			_ = syscall.Kill(os.Getpid(), caught.(syscall.Signal))
		case <-done:
		}
	}()
	defer func() {
		signal.Stop(signals)
		close(done)
		restore()
		resultErr = errors.Join(resultErr, restoreErr)
	}()

	fmt.Fprintln(wizard.output, prompt)
	fmt.Fprint(wizard.output, "\x1b[?25l")
	// Leave room for the banner, help line, heading and cursor.
	pageRows := rows - strings.Count(setupBanner(rows, cols), "\n") - 6
	height := min(len(options), max(1, pageRows))
	selected := slices.IndexFunc(options, func(option wizardOption) bool { return option.value == fallback })
	selected = max(selected, 0)
	top := max(0, selected-height+1)
	clearRows := func() { fmt.Fprintf(wizard.output, "\x1b[%dA\r\x1b[J", height) }
	render := func() {
		for index := top; index < top+height; index++ {
			marker := "  "
			if index == selected {
				marker = "> "
			}
			label := []rune(options[index].label)
			if len(label) > cols-4 {
				label = append(label[:cols-5], '…')
			}
			fmt.Fprintln(wizard.output, marker+string(label))
		}
	}
	render()
	defer func() {
		clearRows()
		fmt.Fprint(wizard.output, "\x1b[?25h")
		if value != "" && resultErr == nil {
			fmt.Fprintln(wizard.output, "  "+options[selected].label)
		}
	}()

	var escape byte
	typed := ""
	var input [1]byte
	for {
		var key byte
		var err error
		if wizard.reader.Buffered() != 0 {
			key, err = wizard.reader.ReadByte()
		} else {
			// Leave keystrokes after Enter for a following prompt or the parent shell.
			_, err = io.ReadFull(wizard.terminal.input, input[:])
			key = input[0]
		}
		if err != nil {
			if err == io.EOF {
				err = errWizardCancelled
			}
			return "", true, err
		}
		previous := selected
		switch {
		case key == 3 || key == 4:
			return "", true, errWizardCancelled
		case key == '\r' || key == '\n':
			return options[selected].value, true, nil
		case key == 27:
			escape = 27
			typed = ""
		case escape == 27:
			escape = 0
			if key == '[' || key == 'O' {
				escape = key
			}
		case escape != 0:
			if key == 'A' {
				selected = (selected + len(options) - 1) % len(options)
			} else if key == 'B' {
				selected = (selected + 1) % len(options)
			}
			if key >= 0x40 && key <= 0x7e {
				escape = 0
			}
		case key == 8 || key == 127:
			if len(typed) != 0 {
				typed = typed[:len(typed)-1]
			}
		case key >= ' ' && key <= '~' && len(typed) < 128:
			candidate := typed + strings.ToLower(string(key))
			match := slices.IndexFunc(options, func(option wizardOption) bool {
				return option.alias == candidate || strings.HasPrefix(option.value, candidate)
			})
			if match >= 0 {
				typed, selected = candidate, match
			}
		}
		if selected != previous {
			top = min(top, selected)
			top = max(top, selected-height+1)
			clearRows()
			render()
		}
	}
}
