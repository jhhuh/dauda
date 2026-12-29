package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"strings"
	"syscall"
	"time"
)

func terminalSettings(file *os.File, args ...string) (string, error) {
	cmd := exec.Command(tool("stty"), args...)
	cmd.Stdin = file
	b, err := cmd.Output()
	return strings.TrimSpace(string(b)), err
}

func interactiveTerminal() bool {
	if os.Getenv("TERM") == "dumb" {
		return false
	}
	for _, f := range []*os.File{os.Stdin, os.Stdout} {
		if st, err := f.Stat(); err != nil || st.Mode()&os.ModeCharDevice == 0 {
			return false
		}
		if _, err := terminalSettings(f, "-g"); err != nil {
			return false
		}
	}
	return true
}

type terminal struct {
	mode       string
	cols, rows int
	color      bool
	previous   []string
	pasting    bool
}

func (t *terminal) resize() {
	t.cols, t.rows = 80, 24
	if text, err := terminalSettings(os.Stdout, "size"); err == nil {
		var h, w int
		if _, err := fmt.Sscan(text, &h, &w); err == nil && h > 0 && w > 0 {
			t.cols = min(w, 500)
			t.rows = min(h, 250)
		}
	}
	t.previous = nil
}

func (t *terminal) open() error {
	mode, err := terminalSettings(os.Stdin, "-g")
	if err != nil {
		return err
	}
	t.resize()
	_, plain := os.LookupEnv("NO_COLOR")
	t.color = !plain
	if _, err = terminalSettings(os.Stdin, "raw", "-echo", "min", "1", "time", "0"); err != nil {
		return err
	}
	t.mode = mode
	_, err = fmt.Print("\033[?1049h\033[?25l\033[?2004h")
	return err
}

func (t *terminal) close() {
	if t.mode == "" {
		return
	}
	_, _ = terminalSettings(os.Stdin, t.mode)
	t.mode = ""
	fmt.Print("\033[0m\033[?2004l\033[?25h\033[?1049l")
}

func (t *terminal) draw(rows []string) error {
	var b strings.Builder
	if t.previous == nil {
		b.WriteString("\033[2J")
	}
	for i := 0; i < max(len(rows), len(t.previous)); i++ {
		row := ""
		if i < len(rows) {
			row = rows[i]
		}
		if i < len(t.previous) && row == t.previous[i] {
			continue
		}
		fmt.Fprintf(&b, "\033[%d;2H%s\033[K", i+1, row)
	}
	t.previous = rows
	if b.Len() == 0 {
		return nil
	}
	_, err := io.WriteString(os.Stdout, b.String())
	return err
}

// Read synchronously: when the UI yields the terminal to a foreground
// sandbox there must be no other goroutine reading from the user's TTY.
func ttyByte(timeout time.Duration) (byte, bool, error) {
	var set syscall.FdSet
	set.Bits[0] = 1
	tv := syscall.NsecToTimeval(timeout.Nanoseconds())
	n, err := syscall.Select(1, &set, nil, nil, &tv)
	if errors.Is(err, syscall.EINTR) {
		return 0, false, nil
	}
	if err != nil || n == 0 {
		return 0, false, err
	}
	var data [1]byte
	n, err = syscall.Read(0, data[:])
	if n == 0 && err == nil {
		err = io.EOF
	}
	return data[0], n > 0, err
}

func (t *terminal) readKey() (string, error) {
	ch, ok, err := ttyByte(100 * time.Millisecond)
	if !ok || err != nil {
		return "", err
	}
	if ch == 27 {
		seq := ""
		for len(seq) < 32 {
			c, more, err := ttyByte(40 * time.Millisecond)
			if err != nil {
				return "", err
			}
			if !more {
				if seq == "" && !t.pasting {
					return "esc", nil
				}
				return "", nil
			}
			seq += string(c)
			if seq != "[" && seq != "O" && c >= 0x40 && c <= 0x7e {
				break
			}
		}
		if seq == "[200~" {
			t.pasting = true
		}
		if seq == "[201~" {
			t.pasting = false
		}
		if t.pasting {
			return "", nil
		}
		return map[string]string{
			"[A": "up", "OA": "up", "[B": "down", "OB": "down", "[C": "right", "OC": "right", "[D": "left", "OD": "left",
			"[F": "end", "OF": "end", "[H": "home", "OH": "home", "[5~": "page-up", "[6~": "page-down", "[Z": "tab",
		}[seq], nil
	}
	if t.pasting {
		return "", nil
	}
	switch ch {
	case 3, 4:
		return "ctrl-c", nil
	case '\r', '\n':
		return "enter", nil
	case '\t':
		return "tab", nil
	}
	if ch >= 32 && ch < 127 {
		return string(ch), nil
	}
	return "", nil
}

func (d *dashboard) run() error {
	var tty terminal
	signals := make(chan os.Signal, 8)
	signal.Notify(signals, syscall.SIGWINCH, syscall.SIGINT, syscall.SIGTERM, syscall.SIGHUP, syscall.SIGQUIT)
	defer signal.Stop(signals)
	ctx, cancel := context.WithCancel(context.Background())
	type result struct {
		msg string
		err error
	}
	var done chan result
	defer func() {
		cancel()
		tty.close()
		if done != nil {
			<-done
		}
	}()
	if err := tty.open(); err != nil {
		return err
	}
	dirty := true
	next := time.Now().Add(time.Second)
	var check time.Time
	start := func(a uiAction) {
		d.busy = a.label
		ch := make(chan result, 1)
		done = ch
		go func() { msg, err := a.work(ctx); ch <- result{msg, err} }()
		dirty = true
	}
	for {
		select {
		case sig := <-signals:
			if sig != syscall.SIGWINCH {
				return nil
			}
			tty.resize()
			dirty = true
		case r := <-done:
			done = nil
			d.busy = ""
			d.message = r.msg
			if r.err != nil {
				d.message = r.err.Error()
			}
			next = time.Time{}
		default:
		}
		now := time.Now()
		if now.After(next) {
			d.reload()
			next = now.Add(time.Second)
			dirty = true
		}
		if d.watch && done == nil && d.dialog == "" && now.After(check) {
			start(d.root.refreshAction())
			check = now.Add(30 * time.Minute)
		}
		if dirty {
			if err := tty.draw(d.render(tty.cols, tty.rows, tty.color)); err != nil {
				return err
			}
			dirty = false
		}
		key, err := tty.readKey()
		if err != nil {
			return err
		}
		if key == "" {
			continue
		}
		if d.needsSpace(tty.cols, tty.rows) && key != "esc" && key != "q" && key != "ctrl-c" {
			continue
		}
		a := d.key(key)
		dirty = true
		switch {
		case a.quit:
			return nil
		case a.work != nil:
			check = time.Now().Add(30 * time.Minute)
			start(a)
		case a.foreground != nil:
			tty.close()
			err := a.foreground()
			if err != nil {
				d.message = err.Error()
			} else {
				d.message = "Returned to the dashboard."
			}
			if err := tty.open(); err != nil {
				return err
			}
			next = time.Time{}
		}
	}
}
