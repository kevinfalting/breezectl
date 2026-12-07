package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"time"
)

const (
	requestLimit = 64 << 10
	relayTimeout = 120 * time.Second
	pipeFlags    = syscall.O_NOFOLLOW | syscall.O_NONBLOCK
)

var requestID = regexp.MustCompile(`^[a-f0-9]{32}$`)

type reply struct {
	Result json.RawMessage `json:"result,omitempty"`
	Error  string          `json:"error,omitempty"`
}

type readOperation func(context.Context, request) (json.RawMessage, error)

func sessionPrefix() string {
	return fmt.Sprintf("breeze-go-%d-", os.Getuid())
}

func activeSessions() ([]string, error) {
	entries, err := os.ReadDir("/tmp")
	if err != nil {
		return nil, err
	}
	var sessions []string
	for _, entry := range entries {
		if !entry.IsDir() || !strings.HasPrefix(entry.Name(), sessionPrefix()) {
			continue
		}
		info, err := entry.Info()
		if err != nil || info.Mode().Perm()&0077 != 0 {
			continue
		}
		owner, ok := info.Sys().(*syscall.Stat_t)
		if !ok || int(owner.Uid) != os.Getuid() {
			continue
		}
		path := filepath.Join("/tmp", entry.Name())
		if activeLease(path) {
			sessions = append(sessions, path)
		}
	}
	return sessions, nil
}

func activeLease(path string) bool {
	lease, err := os.OpenFile(filepath.Join(path, "active"), os.O_RDONLY|pipeFlags, 0)
	if err != nil {
		return false
	}
	defer lease.Close()
	info, err := lease.Stat()
	if err != nil || !info.Mode().IsRegular() {
		return false
	}
	err = syscall.Flock(int(lease.Fd()), syscall.LOCK_SH|syscall.LOCK_NB)
	return errors.Is(err, syscall.EWOULDBLOCK)
}

func runRelay(ctx context.Context, read readOperation, ready func()) error {
	directory, err := os.MkdirTemp("/tmp", sessionPrefix())
	if err != nil {
		return err
	}
	defer os.RemoveAll(directory)

	root, err := os.OpenRoot(directory)
	if err != nil {
		return err
	}
	defer root.Close()
	lease, err := root.OpenFile("active", os.O_CREATE|os.O_EXCL|os.O_RDWR, 0600)
	if err != nil {
		return err
	}
	defer lease.Close()
	if err := syscall.Flock(int(lease.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		return err
	}
	ready()

	updates := time.NewTicker(100 * time.Millisecond)
	defer updates.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-updates.C:
			entries, err := os.ReadDir(directory)
			if err != nil {
				return err
			}
			for _, entry := range entries {
				if ctx.Err() != nil {
					return nil
				}
				name := entry.Name()
				token, ok := strings.CutSuffix(name, ".request")
				if ok && requestID.MatchString(token) {
					handleRequest(ctx, root, name, token+".reply", read)
				}
			}
		}
	}
}

func handleRequest(ctx context.Context, root *os.Root, name, responseName string, read readOperation) {
	defer root.Remove(name)
	pipe, err := openPipe(root, responseName, os.O_WRONLY)
	if err != nil {
		return
	}
	defer pipe.Close()

	result := relayRequest(ctx, root, name, read)
	output, err := newPipeIO(ctx, pipe, time.Minute)
	if err != nil {
		return
	}
	// A client may disconnect while the API request is in flight.
	_ = json.NewEncoder(output).Encode(result)
}

func relayRequest(ctx context.Context, root *os.Root, name string, read readOperation) reply {
	file, err := root.OpenFile(name, os.O_RDONLY|pipeFlags, 0)
	if err != nil {
		return reply{Error: "could not open the relay request"}
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() {
		return reply{Error: "invalid relay request file"}
	}
	raw, err := io.ReadAll(io.LimitReader(file, requestLimit+1))
	if err != nil || len(raw) > requestLimit {
		return reply{Error: "could not read the relay request within the size limit"}
	}
	var req request
	if err := json.Unmarshal(raw, &req); err != nil {
		return reply{Error: "invalid relay request"}
	}
	if _, err := route(req); err != nil {
		return reply{Error: err.Error()}
	}
	result, err := read(ctx, req)
	if err != nil {
		return reply{Error: err.Error()}
	}
	return reply{Result: result}
}

func openPipe(root *os.Root, name string, mode int) (*os.File, error) {
	file, err := root.OpenFile(name, mode|pipeFlags, 0)
	if err != nil {
		return nil, err
	}
	info, err := file.Stat()
	if err != nil || info.Mode()&os.ModeNamedPipe == 0 {
		file.Close()
		return nil, errors.New("relay response path is not a named pipe")
	}
	return file, nil
}

// macOS does not support Go file deadlines on named pipes.
type pipeIO struct {
	ctx      context.Context
	fd       int
	deadline time.Time
}

func newPipeIO(ctx context.Context, file *os.File, timeout time.Duration) (*pipeIO, error) {
	fd := int(file.Fd())
	if err := syscall.SetNonblock(fd, true); err != nil {
		return nil, err
	}
	return &pipeIO{ctx: ctx, fd: fd, deadline: time.Now().Add(timeout)}, nil
}

func (pipe *pipeIO) Read(buffer []byte) (int, error) {
	for time.Now().Before(pipe.deadline) {
		if err := pipe.ctx.Err(); err != nil {
			return 0, err
		}
		n, err := syscall.Read(pipe.fd, buffer)
		switch {
		case n > 0:
			return n, nil
		case err == nil:
			return 0, io.EOF
		case errors.Is(err, syscall.EAGAIN), errors.Is(err, syscall.EINTR):
			time.Sleep(10 * time.Millisecond)
		default:
			return 0, err
		}
	}
	return 0, os.ErrDeadlineExceeded
}

func (pipe *pipeIO) Write(data []byte) (int, error) {
	total := 0
	for total < len(data) && time.Now().Before(pipe.deadline) {
		if err := pipe.ctx.Err(); err != nil {
			return total, err
		}
		n, err := syscall.Write(pipe.fd, data[total:])
		switch {
		case n > 0:
			total += n
		case errors.Is(err, syscall.EAGAIN), errors.Is(err, syscall.EINTR):
			time.Sleep(10 * time.Millisecond)
		case err == nil:
			return total, io.ErrShortWrite
		default:
			return total, err
		}
	}
	if total < len(data) {
		return total, os.ErrDeadlineExceeded
	}
	return total, nil
}

func askRelay(ctx context.Context, req request) (json.RawMessage, error) {
	if _, err := route(req); err != nil {
		return nil, err
	}
	sessions, err := activeSessions()
	if err != nil {
		return nil, err
	}
	switch len(sessions) {
	case 0:
		return nil, errors.New("no active Breeze relay. Start it in your own Terminal")
	case 1:
		return readWithFormFallback(req, func(req request) (json.RawMessage, error) {
			return askSession(ctx, sessions[0], req)
		})
	default:
		return nil, errors.New("multiple Breeze relays are running. Keep the one for the intended church open")
	}
}

func readWithFormFallback(req request, read func(request) (json.RawMessage, error)) (json.RawMessage, error) {
	result, err := read(req)
	if err == nil || req.Command != "form-entries" || req.Params["details"] != "1" || err.Error() != unexpectedResponseMessage {
		return result, err
	}

	// Breeze can return an unexpected JSON shape for detailed reads of empty forms.
	// Confirm that the regular list is empty before returning a successful result.
	params := maps.Clone(req.Params)
	delete(params, "details")
	entries, fallbackErr := read(request{Command: req.Command, Params: params})
	var rows []json.RawMessage
	if fallbackErr == nil && json.Unmarshal(entries, &rows) == nil && rows != nil && len(rows) == 0 {
		return entries, nil
	}
	return result, err
}

func askSession(ctx context.Context, directory string, req request) (json.RawMessage, error) {
	raw, err := json.Marshal(req)
	if err != nil {
		return nil, err
	}
	if len(raw) > requestLimit {
		return nil, errors.New("relay request exceeded the size limit")
	}
	var random [16]byte
	if _, err := rand.Read(random[:]); err != nil {
		return nil, err
	}
	token := hex.EncodeToString(random[:])
	responseName, pending, name := token+".reply", token+".pending", token+".request"

	root, err := os.OpenRoot(directory)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	if err := syscall.Mkfifo(filepath.Join(directory, responseName), 0600); err != nil {
		return nil, err
	}
	defer root.Remove(responseName)
	// Hold both ends open so the reader can wait before the relay opens its writer.
	pipe, err := openPipe(root, responseName, os.O_RDWR)
	if err != nil {
		return nil, err
	}
	defer pipe.Close()
	input, err := newPipeIO(ctx, pipe, relayTimeout)
	if err != nil {
		return nil, err
	}
	defer root.Remove(pending)
	if err := root.WriteFile(pending, raw, 0600); err != nil {
		return nil, err
	}
	if err := root.Rename(pending, name); err != nil {
		return nil, err
	}
	defer root.Remove(name)

	var result reply
	decoder := json.NewDecoder(io.LimitReader(input, responseLimit*6))
	if err := decoder.Decode(&result); err != nil {
		return nil, fmt.Errorf("could not read the Breeze relay reply: %w", err)
	}
	if result.Error != "" {
		return nil, errors.New(result.Error)
	}
	if result.Result == nil {
		return nil, errors.New("invalid reply from the Breeze relay")
	}
	return result.Result, nil
}
