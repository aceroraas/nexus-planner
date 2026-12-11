package api

import (
	"errors"
	"regexp"
	"strings"
)

const (
	globalSecretPrefix  = "NEXUS_GLOBAL_"
	projectSecretPrefix = "NEXUS_"
)

var (
	secretSeparators = strings.NewReplacer(" ", "_", "-", "_", ".", "_", "/", "_")
	secretInvalid    = regexp.MustCompile(`[^A-Z0-9_]+`)
	secretRepeats    = regexp.MustCompile(`_+`)
	secretPrefix     = regexp.MustCompile(`^NEXUS(?:_GLOBAL)?_?`)
)

// cleanSecretInput uppercases free text and turns separators into underscores.
// It does not remove the Nexus prefix: callers need to see it first.
func cleanSecretInput(raw string) string {
	name := strings.ToUpper(strings.TrimSpace(raw))
	name = secretSeparators.Replace(name)
	name = secretInvalid.ReplaceAllString(name, "_")
	name = secretRepeats.ReplaceAllString(name, "_")
	return strings.Trim(name, "_")
}

// secretSuffix returns the part that follows NEXUS_ or NEXUS_GLOBAL_.
func secretSuffix(raw string) string {
	name := secretPrefix.ReplaceAllString(cleanSecretInput(raw), "")
	return strings.Trim(name, "_")
}

func normalizeGlobalSecretName(raw string) (string, error) {
	suffix := secretSuffix(raw)
	if suffix == "" {
		return "", errors.New("escribí un nombre; el prefijo NEXUS_GLOBAL_ se agrega solo")
	}
	name := globalSecretPrefix + suffix
	if !envSecretName.MatchString(name) {
		return "", errors.New("usá letras, números y guión bajo; máximo 127 caracteres")
	}
	return name, nil
}

func normalizeProjectSecretName(raw string) (string, error) {
	cleaned := cleanSecretInput(raw)
	if strings.HasPrefix(cleaned, "NEXUS_GLOBAL") {
		return "", errors.New("los secretos globales se cargan en la página Secretos, fuera del proyecto")
	}
	suffix := secretSuffix(cleaned)
	if suffix == "" {
		return "", errors.New("escribí un nombre; el prefijo NEXUS_ se agrega solo")
	}
	name := projectSecretPrefix + suffix
	if !envSecretName.MatchString(name) {
		return "", errors.New("usá letras, números y guión bajo; máximo 127 caracteres")
	}
	return name, nil
}
