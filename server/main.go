// Barandaz: a private file manager for one folder on one server.
package main

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"golang.org/x/term"
	"rsc.io/qr"
)

func env(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

func main() {
	if len(os.Args) < 2 {
		usage()
	}
	cmd, args := os.Args[1], os.Args[2:]
	fl := flag.NewFlagSet(cmd, flag.ExitOnError)
	data := fl.String("data", env("BARANDAZ_DATA", "/var/lib/barandaz"), "folder for accounts, sessions and share links")
	switch cmd {
	case "serve":
		root := fl.String("root", env("BARANDAZ_ROOT", "/var/www/uploads"), "folder to manage, / for the whole server")
		home := fl.String("home", env("BARANDAZ_HOME", ""), "first default upload folder, also holds the trash (default: the managed folder)")
		addr := fl.String("addr", env("BARANDAZ_ADDR", "127.0.0.1:8090"), "listen address")
		_ = fl.Parse(args)
		if err := serve(*root, *home, *data, *addr); err != nil {
			log.Fatal(err)
		}
	case "setup":
		user := fl.String("user", "", "username (asked for when empty)")
		stdin := fl.Bool("password-stdin", false, "read the password from standard input")
		totp := fl.Bool("totp", false, "also ask for a code from an authenticator app when signing in")
		_ = fl.Parse(args)
		if err := setup(*data, *user, *stdin, *totp); err != nil {
			log.Fatal(err)
		}
	default:
		usage()
	}
}

func usage() {
	fmt.Fprintln(os.Stderr, "usage: barandaz serve [-root DIR] [-home DIR] [-data DIR] [-addr HOST:PORT]\n       barandaz setup [-data DIR] [-user NAME] [-totp]")
	os.Exit(2)
}

func serve(root, home, data, addr string) error {
	app, err := newApp(root, home, data)
	if err != nil {
		return err
	}
	defer app.root.Close()
	if _, err := app.auth.account(); err != nil {
		return fmt.Errorf("no account yet, run \"barandaz setup\" first: %w", err)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	go app.janitor(ctx)

	srv := &http.Server{
		Addr:              addr,
		Handler:           app.handler(),
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       2 * time.Minute,
		MaxHeaderBytes:    64 << 10,
	}
	go func() {
		<-ctx.Done()
		c, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = srv.Shutdown(c)
	}()
	log.Printf("managing %s on http://%s", root, addr)
	if err := srv.ListenAndServe(); !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

func setup(data, user string, stdin, totp bool) error {
	in := bufio.NewReader(os.Stdin)
	ask := func(label string) (string, error) {
		fmt.Print(label)
		s, err := in.ReadString('\n')
		return strings.TrimSpace(s), err
	}
	var err error
	if user == "" {
		if user, err = ask("Username: "); err != nil {
			return err
		}
	}
	if user == "" {
		return errors.New("username is empty")
	}
	var pass string
	if stdin {
		if pass, err = in.ReadString('\n'); err != nil && pass == "" {
			return err
		}
		pass = strings.TrimRight(pass, "\r\n")
	} else {
		fmt.Print("Password (12 characters or more): ")
		b, err := term.ReadPassword(int(os.Stdin.Fd()))
		fmt.Println()
		if err != nil {
			return err
		}
		fmt.Print("Repeat password: ")
		b2, err := term.ReadPassword(int(os.Stdin.Fd()))
		fmt.Println()
		if err != nil {
			return err
		}
		if string(b) != string(b2) {
			return errors.New("the passwords do not match")
		}
		pass = string(b)
	}
	if len([]rune(pass)) < 12 {
		return errors.New("the password needs at least 12 characters")
	}
	acc := account{Username: user, PasswordHash: hashPassword(pass), Epoch: randomToken()}
	if totp {
		acc.TOTPSecret = newTOTPSecret()
		uri := otpauthURI(user, acc.TOTPSecret)
		if code, err := qr.Encode(uri, qr.L); err == nil {
			printQR(code)
		}
		fmt.Printf("\nScan the code with an authenticator app, or type this key:\n  %s\n\n", acc.TOTPSecret)
		for {
			c, err := ask("6-digit code from the app: ")
			if err != nil {
				return err
			}
			if _, ok := checkTOTP(acc.TOTPSecret, c, time.Now(), 0); ok {
				break
			}
			fmt.Println("That code does not match. Check the clock on both devices and try again.")
		}
	}
	if err := os.MkdirAll(data, 0o700); err != nil {
		return err
	}
	if err := saveJSON(data, accountFile, acc); err != nil {
		return err
	}
	fmt.Println("Account saved. Every earlier session is signed out.")
	return nil
}

func printQR(c *qr.Code) {
	const quiet = 2
	for y := -quiet; y < c.Size+quiet; y += 2 {
		for x := -quiet; x < c.Size+quiet; x++ {
			switch top, bottom := c.Black(x, y), c.Black(x, y+1); {
			case top && bottom:
				fmt.Print(" ")
			case top:
				fmt.Print("▄")
			case bottom:
				fmt.Print("▀")
			default:
				fmt.Print("█")
			}
		}
		fmt.Println()
	}
}
