package main

import (
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

func TestValidateHeaders(t *testing.T) {
	tests := []struct {
		name    string
		headers []string
		wantErr string
	}{
		{name: "valid", headers: []string{"id", "name"}},
		{name: "empty header", headers: []string{"id", ""}, wantErr: "empty header"},
		{name: "duplicate header", headers: []string{"id", "id"}, wantErr: "duplicate header"},
		{name: "empty row", headers: nil, wantErr: "header row is empty"},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			err := validateHeaders(test.headers)
			if test.wantErr == "" && err != nil {
				t.Fatalf("validateHeaders() unexpected error: %v", err)
				return
			}
			if test.wantErr != "" && (err == nil || !strings.Contains(err.Error(), test.wantErr)) {
				t.Fatalf("validateHeaders() error = %v, want containing %q", err, test.wantErr)
			}
		})
	}
}

func TestValidateRows(t *testing.T) {
	rows := make(chan csvRow, 3)
	results := make(chan validationResult, 3)
	rows <- csvRow{rowNumber: 2, fields: []string{"1", "Ada"}}
	rows <- csvRow{rowNumber: 3, fields: []string{"", "Grace"}}
	rows <- csvRow{rowNumber: 4, fields: []string{"3"}}
	close(rows)

	var workers sync.WaitGroup
	workers.Add(1)
	validateRows(t.Context(), []string{"id", "name"}, rows, results, &workers)
	close(results)

	counts := map[string]int{}
	for result := range results {
		if result.valid {
			counts["valid"]++
		} else {
			counts["invalid"]++
		}
	}
	if counts["valid"] != 1 || counts["invalid"] != 2 {
		t.Fatalf("validation counts = %v, want valid=1 invalid=2", counts)
	}
}

func TestValidateStoragePath(t *testing.T) {
	root := t.TempDir()
	inside := filepath.Join(root, "uploads", "file.csv")
	if _, err := validateStoragePath(inside, filepath.Join(root, "uploads")); err != nil {
		t.Fatalf("inside path rejected: %v", err)
	}

	outside := filepath.Join(root, "other", "file.csv")
	if _, err := validateStoragePath(outside, filepath.Join(root, "uploads")); err == nil {
		t.Fatal("outside path was accepted")
	}
}
