package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"slices"
)

const transportFile = configDir + "/transport.json"

var transportModes = []string{"balanced", "bonded", "redundant"}
var transportChoices = []string{"auto", "tcp", "speed", "latency"}

func validTransport(value string) bool {
	return slices.Contains(transportChoices, value)
}

func readTransports(path string) (map[string]string, error) {
	transports := make(map[string]string)
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return transports, nil
	}
	if err != nil {
		return nil, err
	}
	// Read keys individually so duplicate modes cannot overwrite an invalid value.
	decoder := json.NewDecoder(bytes.NewReader(data))
	start, err := decoder.Token()
	if err != nil || start != json.Delim('{') || !json.Valid(data) {
		return nil, fmt.Errorf("check %s: expected a JSON object of transport settings", path)
	}
	for decoder.More() {
		key, err := decoder.Token()
		mode, ok := key.(string)
		if err != nil || !ok || !slices.Contains(transportModes, mode) || transports[mode] != "" {
			return nil, fmt.Errorf("check %s: invalid or repeated mode %q", path, mode)
		}
		var value string
		if err := decoder.Decode(&value); err != nil || !validTransport(value) {
			return nil, fmt.Errorf("check %s: invalid transport for %s", path, mode)
		}
		transports[mode] = value
	}
	return transports, nil
}
