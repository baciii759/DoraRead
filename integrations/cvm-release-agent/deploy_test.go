package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type fakeOperations struct {
	fail    string
	starts  int
	db      string
	stops   int
	backups int
}

func (o *fakeOperations) Acquire(context.Context) (func(), error) { return func() {}, nil }
func (o *fakeOperations) Stop(context.Context) error {
	o.stops++
	if o.fail == "stop" {
		return errors.New("fixture stop error")
	}
	return nil
}
func (o *fakeOperations) Start(context.Context) error {
	o.starts++
	if o.fail == "start" && o.starts == 1 {
		return errors.New("fixture start error")
	}
	if o.starts == 1 && o.db != "" {
		_ = os.WriteFile(o.db, []byte("new user data"), 0600)
	}
	return nil
}
func (o *fakeOperations) Backup(_ context.Context, file string) error {
	o.backups++
	if o.fail == "backup" {
		return errors.New("fixture backup error")
	}
	return os.WriteFile(file, []byte("old user data"), 0600)
}
func (o *fakeOperations) Healthy(_ context.Context, manifest *Manifest) error {
	if o.fail == "health" && manifest != nil {
		return errors.New("fixture unhealthy release")
	}
	return nil
}
func deployFixture(t *testing.T) (*Deployer, *fakeOperations, string, string) {
	t.Helper()
	root := t.TempDir()
	cfg := fixtureConfig()
	cfg.DataDirectory = filepath.Join(root, "deploy")
	cfg.ReleasesDirectory = filepath.Join(root, "releases")
	cfg.BackupDirectory = filepath.Join(root, "backups")
	cfg.CurrentLink = filepath.Join(root, "current")
	for _, dir := range []string{cfg.DataDirectory, cfg.ReleasesDirectory, cfg.BackupDirectory} {
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	previous := filepath.Join(cfg.ReleasesDirectory, "previous")
	_ = os.Mkdir(previous, 0755)
	if err := os.Symlink(previous, cfg.CurrentLink); err != nil {
		t.Fatal(err)
	}
	staging, err := os.MkdirTemp(cfg.ReleasesDirectory, "candidate-")
	if err != nil {
		t.Fatal(err)
	}
	db := filepath.Join(root, "user-data.db")
	_ = os.WriteFile(db, []byte("original user data"), 0600)
	ops := &fakeOperations{db: db}
	return &Deployer{cfg: cfg, ops: ops}, ops, staging, previous
}
func TestDeploymentAndReceipt(t *testing.T) {
	deployer, ops, staging, _ := deployFixture(t)
	manifest, _ := fixtureManifest()
	receipt, err := deployer.Apply(context.Background(), staging, manifest, strings.Repeat("a", 64))
	if err != nil || receipt.Status != "deployed" || ops.stops != 1 || ops.backups != 1 {
		t.Fatal(receipt.Status, err)
	}
	current, _ := os.Readlink(deployer.cfg.CurrentLink)
	if current != filepath.Join(deployer.cfg.ReleasesDirectory, manifest.ID()) {
		t.Fatal("release not selected")
	}
	again, err := deployer.Apply(context.Background(), "unused", manifest, strings.Repeat("a", 64))
	if err != nil || again.Status != "already_deployed" || ops.stops != 1 {
		t.Fatal("deployment is not idempotent", err)
	}
	older := manifest
	older.RunNumber = 4
	older.RunID = "400"
	skipped, err := deployer.Apply(context.Background(), "unused", older, strings.Repeat("b", 64))
	if err != nil || skipped.Status != "superseded" || ops.stops != 1 {
		t.Fatal("older build replaced the current release", err)
	}
}
func TestFailedDeploymentRestoresCodeAndKeepsCurrentUserData(t *testing.T) {
	for _, failure := range []string{"stop", "backup", "start", "health"} {
		t.Run(failure, func(t *testing.T) {
			deployer, ops, staging, previous := deployFixture(t)
			ops.fail = failure
			manifest, _ := fixtureManifest()
			if _, err := deployer.Apply(context.Background(), staging, manifest, strings.Repeat("a", 64)); err == nil {
				t.Fatal("failure accepted")
			}
			current, _ := os.Readlink(deployer.cfg.CurrentLink)
			if current != previous || ops.starts == 0 {
				t.Fatal("previous code was not recovered")
			}
			if failure == "health" {
				data, _ := os.ReadFile(ops.db)
				if string(data) != "new user data" {
					t.Fatal("rollback overwrote user data with an old backup")
				}
			}
			if _, err := os.Stat(filepath.Join(deployer.cfg.DataDirectory, "current.json")); !os.IsNotExist(err) {
				t.Fatal("failed deployment was recorded as successful")
			}
		})
	}
}
