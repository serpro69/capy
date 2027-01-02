package main

import (
	"context"
	"testing"

	"github.com/serpro69/capy/internal/vault"
	"github.com/serpro69/capy/internal/vault/tui"
	"github.com/spf13/cobra"
	"github.com/stretchr/testify/require"
)

// Each command that opens the TUI hands it the mouse opt-out, and leaves it
// unset where the operator did not ask for it.
func TestVaultTUINoMouse(t *testing.T) {
	path := deleteFixture(t, deleteTestID)
	for _, command := range []struct {
		mode string
		new  func(*vaultEnv, tuiLauncher) *cobra.Command
		args []string
	}{
		{"list", newVaultListCmd, nil},
		{"search", newVaultSearchCmd, []string{"needle"}},
		{"view", newVaultShowCmd, []string{deleteTestID}},
	} {
		for _, noMouse := range []bool{false, true} {
			args := append([]string{"--tui"}, command.args...)
			name := command.mode
			if noMouse {
				args, name = append(args, "--no-mouse"), name+" --no-mouse"
			}
			t.Run(name, func(t *testing.T) {
				var got tui.Options
				launch := func(cmd *cobra.Command, env *vaultEnv, opts tui.Options) error {
					return runVaultTUI(cmd, env, opts, func(_ context.Context, _ *vault.VaultStore, opts tui.Options) (tui.Action, error) {
						got = opts
						return tui.Action{}, nil
					})
				}
				cmd := command.new(&vaultEnv{dbPath: path}, launch)
				cmd.Flags().Bool("tui", false, "")
				cmd.SetArgs(args)
				require.NoError(t, cmd.ExecuteContext(t.Context()))
				require.Equal(t, command.mode, got.Mode)
				require.Equal(t, noMouse, got.NoMouse)
			})
		}
	}
}
