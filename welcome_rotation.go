package main

import (
	"log"
	"math/rand"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

type welcomeRotation struct {
	mu    sync.Mutex
	files []string
	index int
	last  string
}

func loadWelcomeRotation(folder string) *welcomeRotation {
	rotation := &welcomeRotation{}

	entries, err := os.ReadDir(folder)
	if err != nil {
		log.Printf("Could not read %s, using welcome.png: %v", folder, err)
		return rotation
	}

	for _, entry := range entries {
		if !entry.Type().IsRegular() {
			continue
		}

		switch strings.ToLower(filepath.Ext(entry.Name())) {
		case ".gif", ".png":
			rotation.files = append(rotation.files, filepath.Join(folder, entry.Name()))
		}
	}

	// Start at the end so the first pick triggers a shuffle.
	rotation.index = len(rotation.files)
	return rotation
}

func (r *welcomeRotation) next() string {
	r.mu.Lock()
	defer r.mu.Unlock()

	if len(r.files) == 0 {
		return "welcome.png"
	}

	if r.index == len(r.files) {
		rand.Shuffle(len(r.files), func(i, j int) {
			r.files[i], r.files[j] = r.files[j], r.files[i]
		})

		// Avoid repeating the last file across two rounds.
		if len(r.files) > 1 && r.files[0] == r.last {
			r.files[0], r.files[1] = r.files[1], r.files[0]
		}
		r.index = 0
	}

	r.last = r.files[r.index]
	r.index++
	return r.last
}
