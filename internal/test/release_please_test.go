package test

import (
	"encoding/json"
	"os"
	"regexp"
	"strings"
	"testing"

	"github.com/rshade/finfocus-spec/sdk/go/registry"
	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"
)

func TestReleasePleaseConfiguration(t *testing.T) {
	raw, err := os.ReadFile("../../release-please-config.json")
	require.NoError(t, err)
	var cfg struct {
		Packages map[string]map[string]any `json:"packages"`
	}
	require.NoError(t, json.Unmarshal(raw, &cfg))
	pkg := cfg.Packages["."]
	require.NotNil(t, pkg)
	for key, want := range map[string]any{
		"release-type": "go", "bump-minor-pre-major": true,
		"bump-patch-for-minor-pre-major": true, "changelog-path": "CHANGELOG.md",
		"draft": false, "prerelease": false, "package-name": "finfocus-plugin-aws-ce",
		"include-component-in-tag": false, "initial-version": "0.1.0",
	} {
		require.Equal(t, want, pkg[key], key)
	}
	require.Equal(t, []any{
		map[string]any{"type": "feat", "section": "Features", "hidden": false},
		map[string]any{"type": "fix", "section": "Bug Fixes", "hidden": false},
		map[string]any{"type": "docs", "section": "Documentation", "hidden": false},
		map[string]any{"type": "chore", "section": "Miscellaneous", "hidden": true},
		map[string]any{"type": "test", "section": "Tests", "hidden": true},
	}, pkg["changelog-sections"])
	raw, err = os.ReadFile("../../.release-please-manifest.json")
	require.NoError(t, err)
	var manifest map[string]string
	require.NoError(t, json.Unmarshal(raw, &manifest))
	version := manifest["."]
	require.True(t, validReleaseVersion(version), "invalid release manifest version: %q", version)
}

func validReleaseVersion(version string) bool {
	return regexp.MustCompile(`^(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$`).MatchString(version) &&
		(version == "0.0.0" || !strings.HasPrefix(version, "0.0."))
}

func TestReleaseManifestAllowsFutureVersions(t *testing.T) {
	for _, version := range []string{"0.0.0", "0.1.0", "0.1.1", "0.2.0", "1.0.0", "10.4.3"} {
		require.True(t, validReleaseVersion(version), version)
	}
	for _, version := range []string{"", "0.0.1", "0.1", "v0.1.0", "01.1.0", "0.1.0-rc.1", "broken"} {
		require.False(t, validReleaseVersion(version), version)
	}
}

func TestPluginManifests(t *testing.T) {
	raw, err := os.ReadFile("../../release-please-config.json")
	require.NoError(t, err)
	type extraFile struct {
		Type     string `json:"type"`
		Path     string `json:"path"`
		JSONPath string `json:"jsonpath"`
	}
	var config struct {
		Packages map[string]struct {
			ExtraFiles []extraFile `json:"extra-files"`
		} `json:"packages"`
	}
	require.NoError(t, json.Unmarshal(raw, &config))
	require.ElementsMatch(t, []extraFile{
		{Type: "json", Path: "manifest.json", JSONPath: "$.metadata.version"},
		{Type: "yaml", Path: "manifest.yaml", JSONPath: "$.metadata.version"},
	}, config.Packages["."].ExtraFiles)
	raw, err = os.ReadFile("../../.release-please-manifest.json")
	require.NoError(t, err)
	var releaseVersions map[string]string
	require.NoError(t, json.Unmarshal(raw, &releaseVersions))
	for _, name := range []string{"manifest.json", "manifest.yaml"} {
		raw, err = os.ReadFile("../../" + name)
		require.NoError(t, err)
		require.NotContains(t, string(raw), "pulumicost")
		var manifest map[string]any
		if strings.HasSuffix(name, "json") {
			require.NoError(t, json.Unmarshal(raw, &manifest))
		} else {
			require.NoError(t, yaml.Unmarshal(raw, &manifest))
		}
		metadata, ok := manifest["metadata"].(map[string]any)
		require.True(t, ok)
		require.Equal(t, "aws-ce", metadata["name"])
		require.Equal(t, releaseVersions["."], metadata["version"], name)
		spec, ok := manifest["specification"].(map[string]any)
		require.True(t, ok)
		require.Equal(t, []any{"actual_costs", "projected_costs", "budgets", "recommendations", "batch_cost", "resolve_resource_types", "contract_commitments"}, spec["capabilities"])
		for _, capability := range spec["capabilities"].([]any) {
			require.True(t, registry.IsValidPluginCapability(capability.(string)), "%s: %v", name, capability)
		}
	}
}
