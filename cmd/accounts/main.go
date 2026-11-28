package main

import (
	"bufio"
	"bytes"
	"context"
	"flag"
	"fmt"
	"io"
	"os"

	"go.uber.org/zap"
	"golang.org/x/term"
	"vrec/internal/account"
	"vrec/internal/config"
	"vrec/internal/repository"
	"vrec/pkg/logger"
)

func main() {
	startupLog := logger.NewStartupLogger()
	path := flag.String("config", "config.toml", "server config path")
	flag.Parse()
	if flag.NArg() != 2 || (flag.Arg(0) != "create" && flag.Arg(0) != "reset-password") {
		startupLog.Fatal("usage: vrec-accounts [-config config.toml] create|reset-password USERNAME")
	}
	cfg, err := config.Load(*path)
	if err != nil {
		startupLog.Fatal("failed to load config", zap.Error(err))
	}
	zapLog, err := logger.NewLogger(&cfg.Logger)
	if err != nil {
		startupLog.Fatal("failed to create logger", zap.Error(err))
	}
	defer zapLog.Sync()
	password, err := readPassword()
	if err != nil {
		zapLog.Fatal("failed to read password", zap.Error(err))
	}
	defer clear(password)
	db, err := repository.NewDB(&cfg.DB)
	if err != nil {
		zapLog.Fatal("failed to open database", zap.Error(err))
	}
	defer db.Close()
	store := account.NewStore(db)
	if flag.Arg(0) == "create" {
		err = store.Create(context.Background(), flag.Arg(1), password)
	} else {
		err = store.ResetPassword(context.Background(), flag.Arg(1), password)
	}
	if err != nil {
		zapLog.Fatal("account operation failed", zap.Error(err))
	}
	fmt.Println("完成")
}

func readPassword() ([]byte, error) {
	fd := int(os.Stdin.Fd())
	if !term.IsTerminal(fd) {
		password, err := bufio.NewReaderSize(os.Stdin, 128).ReadSlice('\n')
		if err != nil && err != io.EOF {
			return nil, err
		}
		return bytes.TrimSuffix(bytes.TrimSuffix(password, []byte("\n")), []byte("\r")), nil
	}
	fmt.Fprint(os.Stderr, "密码：")
	password, err := term.ReadPassword(fd)
	fmt.Fprintln(os.Stderr)
	if err != nil {
		return nil, err
	}
	fmt.Fprint(os.Stderr, "确认密码：")
	confirmation, err := term.ReadPassword(fd)
	fmt.Fprintln(os.Stderr)
	defer clear(confirmation)
	if err != nil {
		return nil, err
	}
	if !bytes.Equal(password, confirmation) {
		return nil, fmt.Errorf("两次输入不一致")
	}
	return password, nil
}
