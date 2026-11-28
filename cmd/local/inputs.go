package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"vrec/internal/repository"
)

type fileTask struct {
	audioPath   string
	summaryOnly bool
	complete    bool
	state       *repository.BatchFile
}

func findAudioFiles(path, outputDir string, needSummary bool, state map[string]repository.BatchFile) ([]fileTask, error) {
	info, err := os.Stat(path)
	if err != nil {
		return nil, err
	}

	supportedExtensions := map[string]bool{
		".mp3":  true,
		".wav":  true,
		".m4a":  true,
		".ogg":  true,
		".flac": true,
		".aac":  true,
		".wma":  true,
	}

	var files []fileTask
	if info.IsDir() {
		entries, err := os.ReadDir(path)
		if err != nil {
			return nil, err
		}
		for _, entry := range entries {
			if !entry.IsDir() {
				ext := strings.ToLower(filepath.Ext(entry.Name()))
				if supportedExtensions[ext] {
					files = append(files, fileTask{audioPath: filepath.Join(path, entry.Name())})
				}
			}
		}
	} else {
		ext := strings.ToLower(filepath.Ext(path))
		if supportedExtensions[ext] {
			files = append(files, fileTask{audioPath: path})
		}
	}

	outputOwners := make(map[string]string)
	for path := range state {
		for _, output := range outputNames(path) {
			if fileExists(filepath.Join(outputDir, output)) {
				outputOwners[output] = path
			}
		}
	}
	for i, file := range files {
		absPath, err := filepath.Abs(file.audioPath)
		if err != nil {
			return nil, err
		}
		files[i].audioPath = absPath
		for _, output := range outputNames(absPath) {
			if previous, exists := outputOwners[output]; exists && previous != absPath {
				return nil, fmt.Errorf("output %q would be shared by %q and %q", output, previous, absPath)
			}
			outputOwners[output] = absPath
		}
	}

	for i, file := range files {
		names := outputNames(file.audioPath)
		if fileExists(filepath.Join(outputDir, names[0])) {
			files[i].summaryOnly = needSummary && !fileExists(filepath.Join(outputDir, names[2]))
			files[i].complete = !files[i].summaryOnly
		}
	}
	return files, nil
}

func outputNames(path string) [3]string {
	name := getBasename(path)
	return [3]string{name + ".txt", name + "_raw.txt", name + summarySuffix}
}

func getBasename(path string) string {
	filename := filepath.Base(path)
	return filename[:len(filename)-len(filepath.Ext(filename))]
}

func fileExists(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.Mode().IsRegular()
}
