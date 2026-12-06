package main

import (
	"os"
	"strings"
)

const (
	legacyEnvPrefix  = "FOLIO_"
	currentEnvPrefix = "DORAREAD_"
)

func environment(name string) string {
	if value := strings.TrimSpace(os.Getenv(currentEnvPrefix + name)); value != "" {
		return value
	}
	return strings.TrimSpace(os.Getenv(legacyEnvPrefix + name))
}
