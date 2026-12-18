package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"regexp"
	"strings"
)

const priorityFile = configDir + "/priorities.json"

var linkName = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,31}$`)

func validatePriorities(priorities map[string]string) error {
	if priorities == nil {
		return errors.New("expected a map of link priorities")
	}
	for name, priority := range priorities {
		if !linkName.MatchString(name) {
			return fmt.Errorf("invalid link name %q", name)
		}
		switch priority {
		case "primary", "secondary", "backup", "never", "auto":
		default:
			return fmt.Errorf("invalid priority for %s", name)
		}
	}
	return nil
}

func readPriorities(file string) (map[string]string, error) {
	priorities := make(map[string]string)
	data, err := os.ReadFile(file)
	if errors.Is(err, os.ErrNotExist) {
		return priorities, nil
	}
	if err == nil {
		err = json.Unmarshal(data, &priorities)
	}
	if err == nil {
		err = validatePriorities(priorities)
	}
	if err != nil {
		return nil, fmt.Errorf("check %s: %w", file, err)
	}
	return priorities, nil
}

func parsePriorities(value string) (map[string]string, error) {
	priorities := make(map[string]string)
	for _, entry := range strings.Fields(value) {
		name, priority, ok := strings.Cut(entry, ":")
		if !ok || priority == "" || priorities[name] != "" {
			return nil, errors.New("check the saved link priorities")
		}
		priorities[name] = priority
	}
	return priorities, validatePriorities(priorities)
}

func priorityFor(priorities map[string]string, name string) string {
	if p := priorities[name]; p != "" {
		return p
	}
	return "primary"
}

func effectivePriority(name, priority string) string {
	if priority != "auto" {
		return priority
	}
	// GL.iNet calls its Wi-Fi repeater wwan. Linux cellular devices use wwan0, wwan1, etc.
	if strings.HasPrefix(name, "modem") || strings.HasPrefix(name, "tethering") ||
		(strings.HasPrefix(name, "wwan") && len(name) > 4 && name[4] >= '0' && name[4] <= '9') {
		return "secondary"
	}
	return "primary"
}
