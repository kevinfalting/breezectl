package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"maps"
	"os"
	"os/exec"
	"os/signal"
	"slices"
	"strings"
	"syscall"
)

const cliName = "breezectl"

func usage(w io.Writer) {
	fmt.Fprintln(w, "CLI for Breeze ChMS. The relay starts in read-only mode by default.")
	fmt.Fprintln(w, "Usage: "+cliName+" <command> [options]")
	fmt.Fprintln(w, "Commands:")
	fmt.Fprintf(w, "  %-29s %s\n", "serve [--rw] SUBDOMAIN", "Start the credential relay in your own Terminal")
	for _, name := range slices.Sorted(maps.Keys(reads)) {
		fmt.Fprintf(w, "  %-29s %s\n", name, reads[name].help)
	}
	fmt.Fprintln(w, "Write commands (require serve --rw):")
	for _, name := range slices.Sorted(maps.Keys(writes)) {
		fmt.Fprintf(w, "  %-29s %s\n", name, writes[name].help)
	}
	fmt.Fprintln(w, "Use "+cliName+" <command> --help for options.")
}

func run(ctx context.Context, args []string, stdout, stderr io.Writer) error {
	if len(args) == 0 || args[0] == "--help" || args[0] == "-h" {
		usage(stdout)
		return nil
	}
	name, args := args[0], args[1:]
	if name == "serve" {
		return runServe(ctx, args, stdout, stderr)
	}
	op, write, ok := findOperation(name)
	if !ok {
		return errors.New("unknown command. Run " + cliName + " --help")
	}

	req := request{Command: name, Params: make(map[string]string)}
	flags := flag.NewFlagSet(name, flag.ContinueOnError)
	flags.SetOutput(stderr)
	flags.Usage = func() {
		fmt.Fprintf(stderr, "Usage: %s %s", cliName, name)
		if op.positional != "" {
			fmt.Fprintf(stderr, " %s", strings.ToUpper(op.positional))
		}
		fmt.Fprintf(stderr, " [options]\n%s\n", op.help)
		flags.PrintDefaults()
	}
	var count bool
	if !write {
		flags.BoolVar(&count, "count", false, "Print the number of items returned by this request")
	}
	options := make(map[string]option)
	for _, opt := range op.required {
		flags.String(opt.name, "", opt.help+" (required)")
		options[opt.name] = opt
	}
	for _, opt := range op.options {
		options[opt.name] = opt
		if opt.kind == "1" || opt.kind == "true" {
			flags.Bool(opt.name, false, opt.help)
		} else {
			flags.String(opt.name, "", opt.help)
		}
	}
	if op.positional != "" && len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		req.Params[op.positional], args = args[0], args[1:]
	}
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if flags.NArg() != 0 {
		return errors.New("unexpected positional argument. See --help")
	}
	flags.Visit(func(f *flag.Flag) {
		opt, present := options[f.Name]
		if !present {
			return
		}
		value := f.Value.String()
		if opt.kind == "1" || opt.kind == "true" {
			if value == "true" {
				req.Params[queryName(opt)] = opt.kind
			}
		} else {
			req.Params[queryName(opt)] = value
		}
	})
	result, err := askRelay(ctx, req)
	if err != nil {
		return err
	}
	if count {
		var rows []json.RawMessage
		if err := json.Unmarshal(result, &rows); err != nil || rows == nil {
			return errors.New("--count requires an array response")
		}
		_, err = fmt.Fprintln(stdout, len(rows))
		return err
	}
	var output bytes.Buffer
	if err := json.Indent(&output, result, "", "  "); err != nil {
		return err
	}
	_, err = fmt.Fprintln(stdout, output.String())
	return err
}

func runServe(ctx context.Context, args []string, stdout, stderr io.Writer) error {
	flags := flag.NewFlagSet("serve", flag.ContinueOnError)
	flags.SetOutput(stderr)
	const syntax = "Usage: breezectl serve [--rw] SUBDOMAIN"
	flags.Usage = func() {
		fmt.Fprintln(stdout, syntax)
		fmt.Fprintln(stdout, "  --rw  Enable write operations for this relay session")
	}
	allowWrites := flags.Bool("rw", false, "Enable write operations for this relay session")
	var subdomain string
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		subdomain, args = args[0], args[1:]
	}
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if subdomain == "" && flags.NArg() == 1 {
		subdomain = flags.Arg(0)
	} else if subdomain == "" || flags.NArg() != 0 {
		return errors.New(syntax)
	}
	return serve(ctx, strings.ToLower(subdomain), *allowWrites, stdout)
}

func serve(ctx context.Context, subdomain string, allowWrites bool, stdout io.Writer) error {
	if !subdomainPattern.MatchString(subdomain) {
		return errors.New("enter the subdomain alone, such as mychurch")
	}
	if err := syscall.Setrlimit(syscall.RLIMIT_CORE, &syscall.Rlimit{}); err != nil {
		return errors.New("could not disable core dumps for the relay")
	}
	key, err := promptKey(ctx)
	if err != nil {
		return err
	}
	api := newBreezeAPI(subdomain, key, allowWrites)
	if _, err := api.execute(ctx, request{Command: "check", Params: map[string]string{}}); err != nil {
		return err
	}
	return runRelay(ctx, api.execute, func() {
		mode := "read-only"
		if allowWrites {
			mode = "read-write"
		}
		fmt.Fprintf(stdout, "Breeze connected (%s). Keep this window open. Press Ctrl+C to disconnect.\n", mode)
	})
}

func promptKey(ctx context.Context) (string, error) {
	tty, err := os.OpenFile("/dev/tty", os.O_RDWR, 0)
	if err != nil {
		return "", errors.New("start the relay in your own Terminal")
	}
	defer tty.Close()
	terminal := func(args ...string) *exec.Cmd {
		cmd := exec.Command("/bin/stty", args...)
		cmd.Stdin = tty
		return cmd
	}
	settings, err := terminal("-g").Output()
	if err != nil {
		return "", errors.New("could not read the terminal settings")
	}
	// Restore settings even if Ctrl+C interrupts the prompt.
	defer func() {
		_ = terminal(strings.TrimSpace(string(settings))).Run()
		fmt.Fprintln(tty)
	}()
	if err := terminal("-echo").Run(); err != nil {
		return "", errors.New("could not hide terminal input")
	}
	fmt.Fprint(tty, "Breeze API key (hidden): ")
	type input struct {
		line string
		err  error
	}
	entered := make(chan input, 1)
	go func() {
		line, err := bufio.NewReader(io.LimitReader(tty, 1024)).ReadString('\n')
		entered <- input{line, err}
	}()
	select {
	case <-ctx.Done():
		return "", ctx.Err()
	case value := <-entered:
		if value.err != nil {
			return "", errors.New("could not read the key from the terminal")
		}
		key := strings.TrimSpace(value.line)
		if !keyPattern.MatchString(key) {
			return "", errors.New("the API key is missing or contains invalid characters")
		}
		return key, nil
	}
}

func main() {
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	if err := run(ctx, os.Args[1:], os.Stdout, os.Stderr); err != nil {
		if ctx.Err() != nil {
			os.Exit(130)
		}
		fmt.Fprintln(os.Stderr, cliName+":", err)
		os.Exit(1)
	}
}
