package main

import (
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/sreenivas-sadhu-prabhakara/lab-sample-barcode-chain-custody/internal/custody"
)

func TestOpenStoreLeavesNothingBehindUntilSomethingIsSaved(t *testing.T) {
	path := filepath.Join(t.TempDir(), "data.json")
	store, err := OpenStore(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); err == nil {
		t.Fatal("opening the tool should not create a file")
	}
	if store.Path() != path {
		t.Errorf("Path = %q, want %q", store.Path(), path)
	}

	var count int
	store.Read(func(r *custody.Register) { count = len(r.TubeTypes) })
	if count == 0 {
		t.Error("a fresh register should come with the starting tube types")
	}
}

func TestWriteSavesAtomicallyAndOwnerOnly(t *testing.T) {
	path := filepath.Join(t.TempDir(), "data.json")
	store, err := OpenStore(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Write(func(r *custody.Register) (bool, error) {
		if err := r.SetLab(custody.Lab{Name: "Guru Labs", Prefix: "GL", RequireOperator: true}); err != nil {
			return false, err
		}
		_, err := r.Intake(custody.IntakeRequest{
			Name: "Lakshmi Narayanan", AgeYears: 41,
			Tubes: []custody.TubeRequest{{TubeType: "serum"}},
		}, time.Now().UTC())
		return err == nil, err
	}); err != nil {
		t.Fatal(err)
	}

	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" {
		if mode := info.Mode().Perm(); mode != 0o600 {
			t.Errorf("the data file is %v; it holds patient names and must be owner-only", mode)
		}
	}

	// No temporary file is left lying about.
	entries, err := os.ReadDir(filepath.Dir(path))
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if strings.Contains(e.Name(), ".tmp-") {
			t.Errorf("an atomic write left %s behind", e.Name())
		}
	}

	// And it loads back with everything in it.
	reopened, err := OpenStore(path)
	if err != nil {
		t.Fatal(err)
	}
	var tubes int
	var name string
	reopened.Read(func(r *custody.Register) {
		tubes = len(r.Tubes)
		name = r.Lab.Name
	})
	if tubes != 1 || name != "Guru Labs" {
		t.Errorf("reloaded %d tubes for %q", tubes, name)
	}
}

func TestWriteSavesEvenWhenTheChangeAlsoReportsAnError(t *testing.T) {
	// A refused scan is appended to the log and then returns an error. That
	// entry has to be saved: the refusal is evidence.
	path := filepath.Join(t.TempDir(), "data.json")
	store, err := OpenStore(path)
	if err != nil {
		t.Fatal(err)
	}
	var accession string
	if err := store.Write(func(r *custody.Register) (bool, error) {
		if err := r.SetLab(custody.Lab{Prefix: "GL", RequireOperator: true}); err != nil {
			return false, err
		}
		got, err := r.Intake(custody.IntakeRequest{Name: "Somebody",
			Tubes: []custody.TubeRequest{{TubeType: "serum"}}}, time.Now().UTC())
		if err == nil {
			accession = got.Tubes[0].Accession
		}
		return err == nil, err
	}); err != nil {
		t.Fatal(err)
	}

	writeErr := store.Write(func(r *custody.Register) (bool, error) {
		result, err := r.Record(custody.ScanRequest{
			Scanned: accession, Station: "analyser", Operator: "Ravi",
		}, time.Now().UTC())
		return result.Event.Seq > 0, err
	})
	if writeErr == nil {
		t.Fatal("the out-of-order scan should have been refused")
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), custody.RefusedOutOfOrder) {
		t.Error("the refused scan should have been saved")
	}
}

func TestOpenStoreRefusesAFileThatDoesNotCheckOut(t *testing.T) {
	dir := t.TempDir()

	t.Run("not JSON at all", func(t *testing.T) {
		path := filepath.Join(dir, "garbage.json")
		if err := os.WriteFile(path, []byte("this is not JSON"), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := OpenStore(path); err == nil {
			t.Fatal("a file that is not JSON must be refused")
		}
	})

	t.Run("an empty file is an empty register", func(t *testing.T) {
		path := filepath.Join(dir, "empty.json")
		if err := os.WriteFile(path, nil, 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := OpenStore(path); err != nil {
			t.Fatalf("an empty file should start an empty register: %v", err)
		}
	})

	t.Run("a custody log somebody edited", func(t *testing.T) {
		path := filepath.Join(dir, "tampered.json")
		store, err := OpenStore(path)
		if err != nil {
			t.Fatal(err)
		}
		var accession string
		if err := store.Write(func(r *custody.Register) (bool, error) {
			if err := r.SetLab(custody.Lab{Prefix: "GL", RequireOperator: true}); err != nil {
				return false, err
			}
			got, err := r.Intake(custody.IntakeRequest{Name: "Somebody",
				Tubes: []custody.TubeRequest{{TubeType: "serum"}}}, time.Now().UTC())
			if err == nil {
				accession = got.Tubes[0].Accession
			}
			return err == nil, err
		}); err != nil {
			t.Fatal(err)
		}
		if err := store.Write(func(r *custody.Register) (bool, error) {
			_, err := r.Record(custody.ScanRequest{Scanned: accession, Station: "receipt", Operator: "Asha"}, time.Now().UTC())
			return true, err
		}); err != nil {
			t.Fatal(err)
		}

		// Edit the operator's name in the file, exactly as somebody would who
		// wanted the record to say something else.
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		edited := strings.Replace(string(raw), `"operator": "Asha"`, `"operator": "Ravi"`, 1)
		if edited == string(raw) {
			t.Fatalf("the test did not manage to edit the file:\n%s", raw)
		}
		if err := os.WriteFile(path, []byte(edited), 0o600); err != nil {
			t.Fatal(err)
		}

		_, err = OpenStore(path)
		if err == nil {
			t.Fatal("a custody log that has been edited outside the tool must be refused, not loaded")
		}
		if !strings.Contains(err.Error(), "does not check out") {
			t.Errorf("the refusal should say the record does not check out: %v", err)
		}
		if !strings.Contains(err.Error(), "Nothing has been changed") {
			t.Errorf("the refusal should reassure the reader that nothing was touched: %v", err)
		}
	})

	t.Run("a tube whose patient was removed", func(t *testing.T) {
		path := filepath.Join(dir, "unlinked.json")
		register := custody.New()
		if err := register.SetLab(custody.Lab{Prefix: "GL", RequireOperator: true}); err != nil {
			t.Fatal(err)
		}
		if _, err := register.Intake(custody.IntakeRequest{Name: "Somebody",
			Tubes: []custody.TubeRequest{{TubeType: "serum"}}}, time.Now().UTC()); err != nil {
			t.Fatal(err)
		}
		register.Patients = nil
		raw, err := json.MarshalIndent(register, "", "  ")
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, raw, 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := OpenStore(path); err == nil {
			t.Fatal("a file whose linkage is broken must be refused")
		}
	})
}

func TestOpenStoreCreatesTheDirectoryOnFirstSave(t *testing.T) {
	path := filepath.Join(t.TempDir(), "nested", "deeper", "data.json")
	store, err := OpenStore(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Write(func(r *custody.Register) (bool, error) {
		return true, r.SetLab(custody.Lab{Prefix: "GL", RequireOperator: true})
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); err != nil {
		if _, isPathErr := err.(*fs.PathError); isPathErr {
			t.Fatalf("the data file was not created: %v", err)
		}
		t.Fatal(err)
	}
}

func TestDescribeChain(t *testing.T) {
	register := custody.New()
	if got := describeChain(register); !strings.Contains(got, "no scans") {
		t.Errorf("an empty log reads as %q", got)
	}
	if err := register.SetLab(custody.Lab{Prefix: "GL", RequireOperator: true}); err != nil {
		t.Fatal(err)
	}
	got, err := register.Intake(custody.IntakeRequest{Name: "Somebody",
		Tubes: []custody.TubeRequest{{TubeType: "serum"}}}, time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := register.Record(custody.ScanRequest{
		Scanned: got.Tubes[0].Accession, Station: "receipt", Operator: "Asha",
	}, time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	if line := describeChain(register); !strings.Contains(line, "chain intact") {
		t.Errorf("a sound log reads as %q", line)
	}
	register.Log.Events[0].Operator = "Somebody Else"
	if line := describeChain(register); !strings.Contains(line, "BROKEN") {
		t.Errorf("an edited log should read as broken at startup, not quietly: %q", line)
	}
}
