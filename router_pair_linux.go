package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"syscall"
)

func lockSetup() (*os.File, error) {
	if err := os.MkdirAll(configDir, 0700); err != nil {
		return nil, err
	}
	dir, err := os.Open(configDir)
	if err != nil {
		return nil, err
	}
	if err = syscall.Flock(int(dir.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		dir.Close()
		return nil, errors.New("Setup is already open. Finish it on the other screen first.")
	}
	return dir, nil
}

func routerPair(ctx context.Context) error {
	result := json.NewEncoder(os.Stdout)
	fail := func(message string) error { return result.Encode(map[string]string{"error": message}) }
	var req struct{ Code, Label string }
	if err := json.NewDecoder(io.LimitReader(os.Stdin, 512)).Decode(&req); err != nil {
		return fail("Check the pairing code and server name.")
	}
	lock, err := lockSetup()
	if err != nil {
		return fail(err.Error())
	}
	defer lock.Close()
	if settings, err := readSettings(false); err != nil || settings.enabled {
		return fail("Turn off LinkBond before pairing a server.")
	}
	profile, err := pairClient(ctx, configDir, req.Code, req.Label)
	if err != nil {
		return fail(err.Error())
	}
	if _, err := command("/etc/init.d/linkbond", "restart"); err != nil {
		return fail("Server saved. Restart the router to load it.")
	}
	return result.Encode(map[string]any{"ok": true, "profile": profile})
}
