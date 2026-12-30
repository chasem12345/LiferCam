// Command lcrecord copies one camera's stream to disk for a while, to make
// test footage that LiferCam can replay later.
//
//	lcrecord -config FILE -camera NAME -minutes N [-dir DIR]
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"sort"
	"strings"
	"syscall"
	"time"

	"lifercam/internal/capture"
)

// config is the part of lifercam.json that lcrecord reads. Other fields are
// ignored.
type config struct {
	Cameras []struct {
		Name string `json:"name"`
		URL  string `json:"url"`
	} `json:"cameras"`
}

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "lcrecord:", err)
		os.Exit(1)
	}
}

// expand turns a leading "~/" into the home folder.
func expand(p string) string {
	if p == "~" || strings.HasPrefix(p, "~/") {
		if home, err := os.UserHomeDir(); err == nil {
			return filepath.Join(home, strings.TrimPrefix(p, "~"))
		}
	}
	return p
}

// pick finds the named camera's URL in a config file's bytes.
func pick(data []byte, name string) (string, error) {
	var c config
	if err := json.Unmarshal(data, &c); err != nil {
		return "", fmt.Errorf("the config file is not valid JSON: %v", err)
	}
	var names []string
	for _, cam := range c.Cameras {
		if cam.Name == name {
			if cam.URL == "" {
				return "", fmt.Errorf("camera %q has no url in the config", name)
			}
			return cam.URL, nil
		}
		names = append(names, cam.Name)
	}
	return "", fmt.Errorf("no camera called %q in the config (it has: %s)", name, strings.Join(names, ", "))
}

func run() error {
	cfgPath := flag.String("config", "~/lifercam/config/lifercam.json", "config file with the camera list")
	camera := flag.String("camera", "", "name of the camera to record")
	minutes := flag.Float64("minutes", 0, "how long to record, in minutes")
	dir := flag.String("dir", "~/lifercam/footage", "folder for the files")
	seg := flag.Int("segment", 600, "seconds in each file")
	flag.Parse()
	if *camera == "" || *minutes <= 0 {
		flag.Usage()
		return errors.New("give -camera and -minutes")
	}
	data, err := os.ReadFile(expand(*cfgPath))
	if err != nil {
		return fmt.Errorf("could not read the config: %v", err)
	}
	url, err := pick(data, *camera)
	if err != nil {
		return err
	}
	outDir := expand(*dir)
	before := listing(outDir)

	fmt.Printf("recording %s from %s for %.1f minutes into %s\n", *camera, capture.Redact(url), *minutes, outDir)
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	started := time.Now()
	err = capture.Record(ctx, capture.RecordOptions{
		URL: url, Camera: *camera, Dir: outDir, SegmentSeconds: *seg,
		Duration: time.Duration(*minutes * float64(time.Minute)),
	})
	fmt.Printf("recorded for %s\n", time.Since(started).Round(time.Second))
	files := 0
	after := listing(outDir)
	names := make([]string, 0, len(after))
	for name := range after {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		if before[name] != after[name] {
			fmt.Printf("  %s  %d bytes\n", filepath.Join(outDir, name), after[name])
			files++
		}
	}
	if files == 0 && err == nil {
		err = errors.New("no files were written")
	}
	return err
}

// listing maps file names in dir to their sizes.
func listing(dir string) map[string]int64 {
	out := map[string]int64{}
	ents, _ := os.ReadDir(dir)
	for _, e := range ents {
		if info, err := e.Info(); err == nil && !e.IsDir() {
			out[e.Name()] = info.Size()
		}
	}
	return out
}
