package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"

	"go.uber.org/zap"

	"vrec/internal/config"
	"vrec/internal/model"
	"vrec/internal/repository"
	"vrec/internal/service"
	"vrec/pkg/logger"
)

const defaultOutputDir = "output"
const batchDBName = "batch.db"

func main() {
	args := os.Args[1:]
	if len(args) > 0 && args[0] == "view" {
		args = args[1:]
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := runLocal(ctx, args); err != nil && !errors.Is(err, flag.ErrHelp) {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func runLocal(ctx context.Context, args []string) error {
	flags := flag.NewFlagSet("vrec-local", flag.ContinueOnError)
	configPath := flags.String("config", "config.toml", "batch configuration file")
	workers := flags.Int("workers", 2, "maximum concurrent jobs")
	path := flags.String("path", "", "audio file or directory to register")
	output := flags.String("output", "", "override the batch output directory")
	port := flags.Int("port", 18082, "local panel HTTP port")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if flags.NArg() != 0 || *workers < 1 {
		return errors.New("expected only flags and at least one worker")
	}
	cfg, err := config.Load(*configPath)
	if err != nil {
		return fmt.Errorf("load batch configuration: %w", err)
	}
	log, err := logger.NewLogger(&cfg.Logger)
	if err != nil {
		return err
	}
	defer log.Sync()
	if *output != "" {
		cfg.Input.OutputDir = *output
	}
	if *path != "" {
		cfg.Input.Path = *path
	}
	outputDir := batchOutputDir(cfg.Input)
	if err := os.MkdirAll(outputDir, 0755); err != nil {
		return err
	}
	store, err := repository.OpenBatchStore(ctx, filepath.Join(outputDir, batchDBName), false)
	if err != nil {
		return err
	}
	defer store.Close()
	imported, err := importAudioFiles(ctx, store, cfg, outputDir)
	if err != nil {
		return err
	}
	log.Info("batch audio registered", zap.Int("files", len(imported)))

	transcriber := batchTranscriber{
		storage:   service.NewS3Service(cfg, log),
		asr:       service.NewASRService(&cfg.ASR, log),
		llm:       service.NewLLMService(&cfg.LLM, log),
		audio:     service.NewAudioService(log),
		outputDir: outputDir,
		store:     store,
		log:       log,
	}
	controller := newBatchController(ctx, store, imported, *workers, transcriber.runTask, log)
	defer controller.close()
	return serveViewer(ctx, store, outputDir, *port, controller)
}

func importAudioFiles(ctx context.Context, store *repository.BatchStore, cfg *config.Config, outputDir string) (map[string]fileTask, error) {
	state, err := store.Load(ctx)
	if err != nil {
		return nil, err
	}
	input := cfg.Input.Path
	if input == "" {
		input = "audio"
	}
	files, err := findAudioFiles(input, outputDir, cfg.LLM.Enabled, state)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	imported := make(map[string]fileTask, len(files))
	for _, file := range files {
		saved := state[file.audioPath]
		switch {
		case file.complete:
			saved.Status = model.OrderStatusSuccess
			saved.Failure = ""
		case saved.Status == "", saved.Status == model.OrderStatusProcessing, saved.Status == model.OrderStatusSuccess:
			saved.Status = model.OrderStatusPending
			saved.Failure = ""
		}
		saved.AudioPath = file.audioPath
		previous := state[file.audioPath]
		if saved != previous {
			if err := store.Save(ctx, saved); err != nil {
				return nil, err
			}
		}
		imported[file.audioPath] = file
	}
	return imported, nil
}

func batchOutputDir(input config.InputConfig) string {
	if input.OutputDir != "" {
		return input.OutputDir
	}
	return defaultOutputDir
}
