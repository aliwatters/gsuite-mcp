package common

import (
	"reflect"
	"strings"

	"github.com/aliwatters/gsuite-mcp/internal/config"
)

const internalModulePkgPrefix = "github.com/aliwatters/gsuite-mcp/internal/"

// ServiceForToolName extracts the service identifier prefix from an MCP tool name
// (for example, "gmail_search" -> "gmail", "citation_lookup" -> "citation").
// Returns "" if the tool name does not correspond to a recognized service.
func ServiceForToolName(toolName string) string {
	if toolName == "" {
		return ""
	}
	prefix, _, _ := strings.Cut(toolName, "_")
	if prefix == "citation" || config.IsKnownService(prefix) {
		return prefix
	}
	return ""
}

// RequiredServicesForTool returns the config service keys required to execute toolName.
// Citation tools require Drive, Sheets, and Slides; all other service tools require
// their matching service key. Returns nil if no service key applies.
func RequiredServicesForTool(toolName string) []string {
	return RequiredServicesForPackage(ServiceForToolName(toolName))
}

// RequiredServicesForPackage returns the config service keys required for a service package name.
func RequiredServicesForPackage(pkg string) []string {
	if pkg == "citation" {
		return []string{"drive", "sheets", "slides"}
	}
	if config.IsKnownService(pkg) {
		return []string{pkg}
	}
	return nil
}

func inferServiceFromType[S any]() string {
	t := reflect.TypeFor[S]()
	for t != nil && t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	if t == nil {
		return ""
	}
	subPkg, ok := strings.CutPrefix(t.PkgPath(), internalModulePkgPrefix)
	if !ok {
		return ""
	}
	if sub, _, found := strings.Cut(subPkg, "/"); found {
		subPkg = sub
	}
	if subPkg == "citation" || config.IsKnownService(subPkg) {
		return subPkg
	}
	return ""
}
