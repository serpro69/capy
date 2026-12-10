package main

import (
	"database/sql"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"

	"github.com/serpro69/capy/internal/sqliteutil"
	"github.com/serpro69/capy/internal/store"
	"github.com/serpro69/capy/internal/terminal"
	"github.com/spf13/cobra"
)

func newEncryptCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "encrypt",
		Short: "Encrypt the knowledge database or rotate its encryption key",
		Long: `Encrypt an unencrypted knowledge database, or rotate the key of an
already-encrypted one.

Before running, stop all servers and other processes using the target database.
This command does not stop them automatically.
Also stop run owners and their execution groups. This rotates knowledge only:
existing run logs remain encrypted with the old key. After updating the selected
credential, explicitly run capy runs reset --discard for each affected owner.
Reset permanently deletes that owner's run logs; v1 has no run-log rekey.

Initial encryption:
  1. Set CAPY_DB_KEY in your shell profile (32+ chars recommended).
  2. Run: capy encrypt
  3. When prompted for the current passphrase, press Enter (empty = unencrypted).

Key rotation:
  1. Set CAPY_DB_KEY to the NEW passphrase.
  2. Run: capy encrypt
  3. Enter the OLD passphrase when prompted.

If CAPY_DB_KEY is unset, the new passphrase is prompted for and confirmed.
Project key files and .env do not supply the old or new rotation passphrase.
After success, update any project credential (store.key_file or CAPY_DB_KEY in
.env) to the new passphrase before restarting servers or other database users.
Credential files are not rewritten automatically.

The original database is preserved as <path>.bak before any changes. It stays
after success: unencrypted after an initial encryption, decryptable by the old
passphrase after a rotation. Delete it once the new database is verified, or
pass --remove-backup. Never commit it; capy setup --db-repo ignores and refuses
*.bak in a database repository.`,
		RunE: runEncrypt,
	}
	cmd.Flags().Bool("remove-backup", false,
		"delete <path>.bak after the new database verifies open (deletion, not guaranteed erasure on SSD/CoW)")
	return cmd
}

func runEncrypt(cmd *cobra.Command, args []string) error {
	return runEncryptWithPrompts(cmd, terminal.ReadPassphrase, terminal.ReadPassphraseConfirm)
}

// runEncryptWithPrompts keeps terminal access injectable without changing the
// rotation contract: prompt for the old key, then use the environment or a
// confirmed prompt for the new key. Normal-access credentials are not resolved.
func runEncryptWithPrompts(cmd *cobra.Command, readPassphrase, confirmPassphrase func(string) (string, error)) error {
	target, err := loadKnowledgeTarget(cmd)
	if err != nil {
		return err
	}

	dbPath := target.dbPath
	if _, err := os.Stat(dbPath); os.IsNotExist(err) {
		return fmt.Errorf("no knowledge base at %s", dbPath)
	} else if err != nil {
		return fmt.Errorf("checking knowledge base at %s: %w", dbPath, err)
	}
	dbPath = resolveDBSymlink(dbPath)

	if _, err := fmt.Fprintln(cmd.ErrOrStderr(), runRotationWarning); err != nil {
		return fmt.Errorf("writing run-cache rotation warning: %w", err)
	}
	oldKey, err := readPassphrase("Current DB passphrase (empty if unencrypted): ")
	if err != nil {
		return fmt.Errorf("reading current passphrase: %w", err)
	}

	newKey := store.EncryptionKeyFromEnv()
	if newKey == "" {
		newKey, err = confirmPassphrase("New passphrase: ")
		if err != nil {
			return fmt.Errorf("reading new passphrase: %w", err)
		}
	}
	if newKey == "" {
		return fmt.Errorf("new passphrase cannot be empty")
	}
	if len(newKey) < store.MinPassphraseLength {
		slog.Warn("encryption passphrase is short — 32+ characters recommended",
			"length", len(newKey))
	}

	removeBackup, err := cmd.Flags().GetBool("remove-backup")
	if err != nil {
		return err
	}
	plaintext := oldKey == ""
	var bakPath string
	if plaintext {
		bakPath, err = encryptPlain(dbPath, newKey)
	} else {
		bakPath, err = rekeyEncrypted(dbPath, oldKey, newKey)
	}
	if err != nil {
		return err
	}
	return printRekeyDone(cmd.ErrOrStderr(), dbPath, bakPath, plaintext, removeBackup)
}

const runRotationWarning = "capy encrypt: knowledge only; run logs are not rekeyed. Stop all affected run owners and old execution groups. After updating the selected credential, explicitly run capy runs reset --discard for each affected owner (permanently deletes its run logs). V1 has no run-log-preserving rekey."

// resolveDBSymlink resolves dbPath through any symlinks so the swap in
// sqliteutil.SwapAndVerify renames the real file rather than replacing the
// symlink with a regular file. Without this, encrypting a knowledge.db kept in a
// separate DB repo and symlinked into the project's .capy/ would destroy the
// link and strand the real file (issue #90). The caller must have already
// confirmed the file exists, so an EvalSymlinks error here is unexpected; we
// warn and keep the original path rather than abort the whole operation.
func resolveDBSymlink(dbPath string) string {
	resolved, err := filepath.EvalSymlinks(dbPath)
	if err != nil {
		slog.Warn("could not resolve DB path symlinks; using original path",
			"path", dbPath, "error", err)
		return dbPath
	}
	return resolved
}

// encryptPlain encrypts an unencrypted database via file copy + PRAGMA rekey and
// returns the path of the unencrypted original it leaves behind.
func encryptPlain(dbPath, newKey string) (string, error) {
	srcDB, err := openUnencrypted(dbPath)
	if err != nil {
		return "", err
	}

	if err := sqliteutil.Checkpoint(srcDB); err != nil {
		srcDB.Close()
		return "", err
	}
	if err := srcDB.Close(); err != nil {
		return "", fmt.Errorf("closing source database: %w", err)
	}

	tmpPath := dbPath + ".enc.tmp"
	if err := copyFile(dbPath, tmpPath); err != nil {
		os.Remove(tmpPath)
		return "", fmt.Errorf("copying database: %w", err)
	}

	tmpDB, err := openWithCipherCodec(tmpPath, "")
	if err != nil {
		os.Remove(tmpPath)
		return "", fmt.Errorf("opening copy for rekey: %w", err)
	}

	// sqlite3mc does not support PRAGMA rekey in WAL journal mode
	if _, err := tmpDB.Exec("PRAGMA journal_mode = DELETE"); err != nil {
		tmpDB.Close()
		os.Remove(tmpPath)
		return "", fmt.Errorf("switching journal mode for rekey: %w", err)
	}

	// security: PRAGMA values cannot use ? placeholders; EscapeSQLString doubles single-quotes
	if _, err := tmpDB.Exec("PRAGMA rekey = '" + store.EscapeSQLString(newKey) + "'"); err != nil {
		tmpDB.Close()
		os.Remove(tmpPath)
		return "", fmt.Errorf("PRAGMA rekey: %w", err)
	}
	tmpDB.Close()

	return sqliteutil.SwapAndVerify(dbPath, tmpPath, newKey)
}

// rekeyEncrypted re-encrypts an already-encrypted database by rotating its key
// via sqliteutil.Rekey (the SQLite backup-API path) and returns the path of the
// old-key backup. The low-level rotation lives in sqliteutil so `capy vault
// rekey` can reuse it; runEncryptWithPrompts owns the user-facing output.
func rekeyEncrypted(dbPath, oldKey, newKey string) (string, error) {
	res, err := sqliteutil.Rekey(dbPath, oldKey, newKey)
	if err != nil {
		return "", err
	}
	return res.BackupPath, nil
}

// printRekeyDone reports success, removes or warns about the backup, and names
// the credential update needed before new stores are opened with the new key.
// The backup is the unencrypted original after an initial encryption and an
// old-key copy after a rotation; for a database linked from a DB repository it
// lies inside that repository.
func printRekeyDone(stderr io.Writer, dbPath, bakPath string, plaintext, removeBackup bool) error {
	fmt.Printf("capy encrypt: done. Encrypted: %s\n", dbPath)
	if removeBackup {
		if err := os.Remove(bakPath); err != nil {
			return fmt.Errorf("database encrypted, but removing the backup %s failed: %w", bakPath, err)
		}
		fmt.Printf("capy encrypt: removed backup %s\n", bakPath)
		fmt.Fprintln(stderr, "capy encrypt: note: deletion is not guaranteed erasure — on SSD/CoW filesystems recoverable copies may remain")
	} else {
		fmt.Printf("capy encrypt: backup at %s\n", bakPath)
		if plaintext {
			fmt.Fprintf(stderr, "capy encrypt: warning: %s is the UNENCRYPTED original database.\n", bakPath)
		} else {
			fmt.Fprintf(stderr, "capy encrypt: warning: %s is still decryptable by the OLD passphrase.\n", bakPath)
		}
		fmt.Fprintln(stderr, "  Delete it once the new database is verified (or pass --remove-backup), and never commit it.")
	}
	fmt.Println("capy encrypt: update any project credential (store.key_file or CAPY_DB_KEY in .env) " +
		"to the new passphrase before restarting servers or other database users.")
	fmt.Println(runRotationWarning)
	return nil
}

func openUnencrypted(dbPath string) (*sql.DB, error) {
	db, err := sql.Open("sqlite3", dbPath)
	if err != nil {
		return nil, fmt.Errorf("opening unencrypted database: %w", err)
	}
	db.SetMaxOpenConns(1)
	if _, err := db.Exec("SELECT count(*) FROM sqlite_master"); err != nil {
		db.Close()
		return nil, fmt.Errorf("database is not readable (is it already encrypted?): %w", err)
	}
	return db, nil
}

func openWithCipherCodec(dbPath, key string) (*sql.DB, error) {
	db, err := sql.Open("sqlite3", store.EncryptedDSN(dbPath, key))
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	return db, nil
}

func copyFile(src, dst string) (err error) {
	srcInfo, err := os.Stat(src)
	if err != nil {
		return err
	}

	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()

	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, srcInfo.Mode())
	if err != nil {
		return err
	}
	defer func() {
		if cerr := out.Close(); err == nil {
			err = cerr
		}
	}()

	_, err = io.Copy(out, in)
	return err
}
