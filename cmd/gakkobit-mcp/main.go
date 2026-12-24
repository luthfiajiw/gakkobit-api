package main

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"strings"

	"golang.org/x/term"
)

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
func run(args []string) error {
	if len(args) == 0 {
		return errors.New("gunakan gakkobit-mcp login|logout|serve [--api-url ORIGIN]")
	}
	command := args[0]
	flags := flag.NewFlagSet(command, flag.ContinueOnError)
	flags.SetOutput(os.Stderr)
	raw := flags.String("api-url", "http://127.0.0.1:8000", "origin API")
	if err := flags.Parse(args[1:]); err != nil {
		return err
	}
	if flags.NArg() != 0 {
		return errors.New("argumen tidak dikenal")
	}
	origin, err := parseOrigin(*raw)
	if err != nil {
		return err
	}
	c := newClient(origin, systemVault{})
	ctx := context.Background()
	switch command {
	case "login":
		if !term.IsTerminal(int(os.Stdin.Fd())) || !term.IsTerminal(int(os.Stderr.Fd())) {
			return errors.New("login harus dilakukan di terminal interaktif")
		}
		fmt.Fprintln(os.Stderr, "API:", origin)
		fmt.Fprint(os.Stderr, "Email: ")
		email, err := bufio.NewReader(os.Stdin).ReadString('\n')
		if err != nil {
			return errors.New("gagal membaca email")
		}
		fmt.Fprint(os.Stderr, "Password: ")
		password, err := term.ReadPassword(int(os.Stdin.Fd()))
		fmt.Fprintln(os.Stderr)
		if err != nil {
			return errors.New("gagal membaca password")
		}
		err = c.login(ctx, strings.TrimSpace(email), string(password))
		for i := range password {
			password[i] = 0
		}
		if err != nil {
			return err
		}
		fmt.Fprintln(os.Stderr, "Login admin berhasil.")
		return nil
	case "logout":
		if err := c.logout(ctx); err != nil {
			return err
		}
		fmt.Fprintln(os.Stderr, "Sesi telah dihapus dan dicabut.")
		return nil
	case "serve":
		return serve(ctx, c)
	default:
		return errors.New("gunakan gakkobit-mcp login|logout|serve [--api-url ORIGIN]")
	}
}
