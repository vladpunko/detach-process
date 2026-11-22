// Created by: Vladislav Punko <iam.vlad.punko@gmail.com>
// Created date: 2026-11-23

//go:build linux || darwin

package main

import (
	"errors"
	"os"
	"testing"
)

func TestCloseOutputsWithNilStderr(t *testing.T) {
	stdout := newTestOutput(t)

	err := closeOutputs(stdout, nil)
	if err != nil {
		t.Fatalf("got error:\n%v\nwant:\n<nil>", err)
	}

	requireClosedFile(t, stdout.file)
}

func TestCloseOutputsWithSharedFile(t *testing.T) {
	stdout := newTestOutput(t)
	stderr := &output{file: stdout.file, path: stdout.path}

	err := closeOutputs(stdout, stderr)
	if err != nil {
		t.Fatalf("got error:\n%v\nwant:\n<nil>", err)
	}

	requireClosedFile(t, stdout.file)
}

func TestCloseOutputsWithSeparateFiles(t *testing.T) {
	stdout := newTestOutput(t)
	stderr := newTestOutput(t)

	err := closeOutputs(stdout, stderr)
	if err != nil {
		t.Fatalf("got error:\n%v\nwant:\n<nil>", err)
	}

	requireClosedFile(t, stdout.file)
	requireClosedFile(t, stderr.file)
}

// Creates a temporary output file for a test.
func newTestOutput(t *testing.T) *output {
	t.Helper()

	file, err := os.CreateTemp(t.TempDir(), "output-*.log")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { file.Close() })

	return &output{file: file, path: file.Name()}
}

// Checks that a file is closed.
func requireClosedFile(t *testing.T, file *os.File) {
	t.Helper()

	_, err := file.Stat()
	if !errors.Is(err, os.ErrClosed) {
		t.Fatalf("got error:\n%v\nwant:\n%v", err, os.ErrClosed)
	}
}
