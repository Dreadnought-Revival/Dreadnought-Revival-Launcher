package offline

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"strings"
	"time"
)

// Ready is what the offline server says once it can be played
// (cmd/offline-server in the server repository).
type Ready struct {
	Event         string `json:"event"`
	Error         string `json:"error"`
	GatewayHost   string `json:"gateway_host"`
	GatewayPort   string `json:"gateway_port"`
	FirmamentHost string `json:"firmament_host"`
	FirmamentPort string `json:"firmament_port"`
	HTTP          string `json:"http"`
	Token         string `json:"token"`
	Username      string `json:"username"`
	CACert        string `json:"ca_cert"`
	Profile       string `json:"profile"`
	SaveDate      string `json:"save_date"`
}

// Server is a running offline server. It ends when Stop is called, and by
// itself when this program goes away (its standard input closes).
type Server struct {
	cmd   *exec.Cmd
	stdin io.WriteCloser
	done  chan struct{}
	// last is the last error the server reported; read it after done.
	last string
}

// Start runs cmd (the offline server with its "run" arguments) and waits until
// it is ready. The caller sets cmd's folder, standard error and window.
func Start(cmd *exec.Cmd, timeout time.Duration) (*Server, Ready, error) {
	var none Ready
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, none, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, none, err
	}
	if err := cmd.Start(); err != nil {
		return nil, none, fmt.Errorf("start the offline server: %w", err)
	}
	s := &Server{cmd: cmd, stdin: stdin, done: make(chan struct{})}
	first := make(chan Ready, 1)
	go func() {
		defer close(s.done)
		lines := bufio.NewScanner(stdout)
		lines.Buffer(make([]byte, 64<<10), 1<<20)
		sent := false
		for lines.Scan() {
			var e Ready
			if json.Unmarshal(lines.Bytes(), &e) != nil {
				continue
			}
			if e.Event == "error" {
				s.last = e.Error
			}
			if !sent && (e.Event == "ready" || e.Event == "error") {
				sent = true
				first <- e
			}
		}
		// Every line is read before Wait closes the pipe.
		_ = cmd.Wait()
	}()
	var e Ready
	select {
	case e = <-first:
	case <-s.done:
		select {
		case e = <-first:
		default:
			return nil, none, errors.New("the offline server ended without saying why, see its log")
		}
	case <-time.After(timeout):
		s.Stop(5 * time.Second)
		return nil, none, errors.New("the offline server did not get ready in time")
	}
	if e.Event != "ready" {
		s.Stop(15 * time.Second)
		return nil, none, errors.New(e.Error)
	}
	if e.GatewayHost != "127.0.0.1" || e.FirmamentHost != "127.0.0.1" || e.Token == "" ||
		!strings.HasPrefix(e.HTTP, "http://127.0.0.1:") {
		s.Stop(15 * time.Second)
		return nil, none, errors.New("the offline server gave an unexpected answer")
	}
	return s, e, nil
}

// Done is closed once the server has ended.
func (s *Server) Done() <-chan struct{} { return s.done }

// Stop asks the server to stop and waits; after timeout it is ended.
func (s *Server) Stop(timeout time.Duration) {
	_, _ = io.WriteString(s.stdin, "stop\n")
	_ = s.stdin.Close()
	select {
	case <-s.done:
	case <-time.After(timeout):
		_ = s.cmd.Process.Kill()
		<-s.done
	}
}
