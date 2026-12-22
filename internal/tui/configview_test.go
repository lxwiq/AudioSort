package tui

import (
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"audiosort/internal/config"

	tea "charm.land/bubbletea/v2"
)

// TestConfigFieldLabelsMatchModalField guards the join key: every fieldSpec
// label must equal the field name carried back in EditModalResult.Field,
// otherwise applyModalResult silently no-ops.
func TestConfigFieldLabelsMatchModalField(t *testing.T) {
	for _, f := range configFields() {
		modal := f.modal(config.DefaultConfig())
		if modal.field != f.label {
			t.Fatalf("field %q builds a modal whose field is %q; they must match", f.label, modal.field)
		}
	}
}

func TestConfigEditsStayOnWorkingCopyUntilSave(t *testing.T) {
	shared := config.DefaultConfig()
	original := shared.ParallelWorkers

	m := NewConfigModel(shared)
	m.applyModalResult(EditModalResult{Confirmed: true, Field: "Workers", Value: 9})

	if m.working.ParallelWorkers != 9 {
		t.Fatalf("working copy should be updated to 9, got %d", m.working.ParallelWorkers)
	}
	if shared.ParallelWorkers != original {
		t.Fatalf("shared config must not change before save, got %d", shared.ParallelWorkers)
	}
}

func TestConfigCommitPropagatesToSharedPointer(t *testing.T) {
	shared := config.DefaultConfig()
	m := NewConfigModel(shared)
	m.working.ParallelWorkers = 7
	m.working.Sources = []string{"googlebooks"}

	// commit propagates in memory without touching disk.
	m.commit()

	if shared.ParallelWorkers != 7 {
		t.Fatalf("save should propagate workers to the shared pointer, got %d", shared.ParallelWorkers)
	}
	if len(shared.Sources) != 1 || shared.Sources[0] != "googlebooks" {
		t.Fatalf("save should propagate sources to the shared pointer, got %v", shared.Sources)
	}
	// The shared slice must not alias the working slice.
	m.working.Sources[0] = "mutated"
	if shared.Sources[0] == "mutated" {
		t.Fatalf("saved sources must be a copy, not alias the working slice")
	}
}

// acquireConfig returns a config whose acquire section, which this screen does
// not show, has been filled in by hand.
func acquireConfig() *config.Config {
	cfg := config.DefaultConfig()
	cfg.Acquire.AudiobookshelfURL = "https://books.example.com"
	cfg.Acquire.MinSeeders = 5
	cfg.Acquire.FeedIndexers = []int{2, 7}
	cfg.Acquire.Exclude = []string{"B0EXAMPLE1"}
	return cfg
}

func TestCloneConfigSharesNothing(t *testing.T) {
	original := acquireConfig()
	clone := cloneConfig(original)
	if !reflect.DeepEqual(clone, original) {
		t.Fatalf("clone = %+v, want %+v", clone, original)
	}

	clone.Sources[0] = "mutated"
	clone.Outputs[0] = "mutated"
	clone.Acquire.FeedIndexers[0] = 99
	clone.Acquire.Exclude[0] = "mutated"

	want := acquireConfig()
	if !reflect.DeepEqual(original, want) {
		t.Errorf("editing the clone changed the original: %+v, want %+v", original, want)
	}
}

func TestConfigResetAndSaveKeepAcquireSection(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yaml")
	config.SetPath(path)
	t.Cleanup(func() { config.SetPath("") })

	shared := acquireConfig()
	shared.ParallelWorkers = 9
	m := NewConfigModel(shared)

	var v subView = m
	v, _ = v.Update(tea.KeyPressMsg{Code: 'r', Text: "r"})
	if msg := v.(ConfigModel).message; !strings.Contains(msg, "acquire section kept") {
		t.Errorf("message = %q, want it to say what the reset kept", msg)
	}
	v, _ = v.Update(tea.KeyPressMsg{Code: 's', Text: "s"})
	if m := v.(ConfigModel); !m.saved {
		t.Fatalf("save failed: %s", m.message)
	}

	loaded, err := config.LoadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if want := config.DefaultConfig().ParallelWorkers; loaded.ParallelWorkers != want {
		t.Errorf("ParallelWorkers = %d, want the default %d", loaded.ParallelWorkers, want)
	}
	if want := acquireConfig().Acquire; !reflect.DeepEqual(loaded.Acquire, want) {
		t.Errorf("Acquire = %+v, want %+v", loaded.Acquire, want)
	}
}
