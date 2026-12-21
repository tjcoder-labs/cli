package tui

import (
	"fmt"
	"strings"
)

// parseMCPAuthFlags consumes leading --bearer and --header flags from a
// /mcp add argument tail, mutating sc in place and returning the
// remaining (non-flag) arguments. It accepts:
//
//	--bearer <token>            → sc.BearerToken
//	--header Key: Value         → sc.Headers["Key"] = "Value"
//	--header Key=Value          → same
//
// Any other leading argument ends parsing (and is returned untouched).
func parseMCPAuthFlags(args []string, sc *MCPServerConfig) ([]string, error) {
	for len(args) > 0 {
		arg := args[0]
		switch {
		case arg == "--bearer":
			if len(args) < 2 {
				return nil, fmt.Errorf("--bearer requires a token value")
			}
			sc.BearerToken = args[1]
			args = args[2:]
		case strings.HasPrefix(arg, "--bearer="):
			sc.BearerToken = strings.TrimPrefix(arg, "--bearer=")
			args = args[1:]
		case arg == "--header":
			if len(args) < 2 {
				return nil, fmt.Errorf("--header requires a Key=Value (or Key: Value) argument")
			}
			k, v, err := splitHeaderPair(args[1])
			if err != nil {
				return nil, err
			}
			if sc.Headers == nil {
				sc.Headers = map[string]string{}
			}
			sc.Headers[k] = v
			args = args[2:]
		case strings.HasPrefix(arg, "--header="):
			k, v, err := splitHeaderPair(strings.TrimPrefix(arg, "--header="))
			if err != nil {
				return nil, err
			}
			if sc.Headers == nil {
				sc.Headers = map[string]string{}
			}
			sc.Headers[k] = v
			args = args[1:]
		default:
			return args, nil
		}
	}
	return args, nil
}

// splitHeaderPair parses "Key: Value" or "Key=Value" into (key, value).
// The key is trimmed and validated non-empty; the value keeps its
// surrounding spaces trimmed.
func splitHeaderPair(s string) (string, string, error) {
	var k, v string
	switch {
	case strings.Contains(s, "="):
		i := strings.Index(s, "=")
		k, v = strings.TrimSpace(s[:i]), strings.TrimSpace(s[i+1:])
	case strings.Contains(s, ":"):
		i := strings.Index(s, ":")
		k, v = strings.TrimSpace(s[:i]), strings.TrimSpace(s[i+1:])
	default:
		return "", "", fmt.Errorf("header %q must be Key=Value or Key: Value", s)
	}
	if k == "" {
		return "", "", fmt.Errorf("header key must not be empty")
	}
	return k, v, nil
}
