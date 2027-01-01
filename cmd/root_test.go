package cmd //nolint:testpackage

import "testing"

func TestRoleNameDefaultsToAdminUnlessTheEnvSaysOtherwise(t *testing.T) {
	t.Setenv(roleNameEnv, "")

	if got := envOr(roleNameEnv, "admin"); got != "admin" {
		t.Errorf("default: got %q", got)
	}

	t.Setenv(roleNameEnv, "bom")

	if got := envOr(roleNameEnv, "admin"); got != "bom" {
		t.Errorf("env: got %q", got)
	}

	if rootCmd.PersistentFlags().Lookup("role-name") == nil {
		t.Error("no top-level --role-name flag")
	}
}
