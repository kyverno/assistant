// Package config reads ~/.config/kai/config.yaml: the default profile, image, dashboard port and runtime.
package config

import (
	"bufio"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// File is the optional user config. Zero values mean "not set".
type File struct {
	Profile       string
	Image         string
	DashboardPort int
	Runtime       string // openshell (default) or docker
}

// Path is the config file kai reads, under the user config directory.
func Path() (string, error) {
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "kai", "config.yaml"), nil
}

// Load reads path. A missing file is an empty config, not an error.
func Load(path string) (File, error) {
	f, err := os.Open(path)
	if err != nil {
		if os.IsNotExist(err) {
			return File{}, nil
		}
		return File{}, err
	}
	defer func() { _ = f.Close() }()
	var c File
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		key, val, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		key, val = strings.TrimSpace(key), strings.TrimSpace(val)
		val = strings.Trim(val, `"'`)
		switch key {
		case "profile":
			c.Profile = val
		case "image":
			c.Image = val
		case "dashboard_port":
			n, err := strconv.Atoi(val)
			if err == nil {
				c.DashboardPort = n
			}
		case "runtime":
			c.Runtime = val
		}
	}
	return c, sc.Err()
}
