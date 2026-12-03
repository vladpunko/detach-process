// Created by: Vladislav Punko <iam.vlad.punko@gmail.com>
// Created date: 2026-11-23

//go:build linux || darwin

package main

import (
	"errors"
	"io"
	"os"
	"testing"
)

// Checks that stdout is closed when stderr is nil.
func TestCloseOutputsClosesStdoutWhenStderrIsNil(t *testing.T) {
	stdout := newTestOutput(t)

	err := closeOutputs(stdout, nil)
	if err != nil {
		t.Fatalf("got error:\n%v\nwant:\n<nil>", err)
	}
	requireClosedFile(t, stdout.file)
}

// Checks that a stdout close error is returned when stderr is nil.
func TestCloseOutputsReturnsErrorForClosedStdout(t *testing.T) {
	stdout := newTestOutput(t)
	err := stdout.file.Close()
	if err != nil {
		t.Fatal(err)
	}

	err = closeOutputs(stdout, nil)
	if err == nil {
		t.Fatalf("got error:\n<nil>\nwant:\nclose error")
	}
}

// Checks that a file shared by stdout and stderr is closed only once.
func TestCloseOutputsClosesSharedFileOnce(t *testing.T) {
	stdout := newTestOutput(t)
	stderr := &output{file: stdout.file, path: stdout.path}

	err := closeOutputs(stdout, stderr)
	if err != nil {
		t.Fatalf("got error:\n%v\nwant:\n<nil>", err)
	}
	requireClosedFile(t, stdout.file)
}

// Checks that stderr is closed even when closing stdout returns an error.
func TestCloseOutputsReturnsErrorAndClosesStderrWhenStdoutCloseFails(t *testing.T) {
	stdout := newTestOutput(t)
	stderr := newTestOutput(t)
	err := stdout.file.Close()
	if err != nil {
		t.Fatal(err)
	}

	err = closeOutputs(stdout, stderr)
	if err == nil {
		t.Fatalf("got error:\n<nil>\nwant:\nclose error")
	}
	requireClosedFile(t, stderr.file)
}

// Checks that stdout is closed when closing stderr returns an error.
func TestCloseOutputsReturnsErrorAndClosesStdoutWhenStderrCloseFails(t *testing.T) {
	stdout := newTestOutput(t)
	stderr := newTestOutput(t)
	err := stderr.file.Close()
	if err != nil {
		t.Fatal(err)
	}

	err = closeOutputs(stdout, stderr)
	if err == nil {
		t.Fatalf("got error:\n<nil>\nwant:\nclose error")
	}
	requireClosedFile(t, stdout.file)
}

// Checks that separate stdout and stderr files are both closed.
func TestCloseOutputsClosesSeparateFiles(t *testing.T) {
	stdout := newTestOutput(t)
	stderr := newTestOutput(t)

	err := closeOutputs(stdout, stderr)
	if err != nil {
		t.Fatalf("got error:\n%v\nwant:\n<nil>", err)
	}
	requireClosedFile(t, stdout.file)
	requireClosedFile(t, stderr.file)
}

// Checks that a regular output file is accepted and remains open.
func TestValidateOpenedOutputAcceptsRegularFile(t *testing.T) {
	file := newTestFile(t)

	err := validateOpenedOutput(file)
	if err != nil {
		t.Fatalf("got error:\n%v\nwant:\n<nil>", err)
	}
	requireOpenFile(t, file)
}

// Checks that a directory returns an error and closes the file.
func TestValidateOpenedOutputReturnsErrorForDirectory(t *testing.T) {
	directory, err := os.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer directory.Close()

	err = validateOpenedOutput(directory)
	if err == nil {
		t.Fatal("got error:\n<nil>\nwant:\nunsupported output file type")
	}
	requireClosedFile(t, directory)
}

// Checks that validation returns an error for a closed file.
func TestValidateOpenedOutputReturnsErrorForClosedFile(t *testing.T) {
	file := newTestFile(t)
	err := file.Close()
	if err != nil {
		t.Fatal(err)
	}

	err = validateOpenedOutput(file)
	if !errors.Is(err, os.ErrClosed) {
		t.Fatalf("got error:\n%v\nwant:\n%v", err, os.ErrClosed)
	}
}

// Checks that a regular input file is accepted and remains open.
func TestValidateOpenedStdinAcceptsRegularFile(t *testing.T) {
	file := newTestFile(t)

	err := validateOpenedStdin(file)
	if err != nil {
		t.Fatalf("got error:\n%v\nwant:\n<nil>", err)
	}
	requireOpenFile(t, file)
}

// Checks that the null device is accepted and remains open as stdin.
func TestValidateOpenedStdinAcceptsNullDevice(t *testing.T) {
	file, err := os.Open(os.DevNull)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()

	err = validateOpenedStdin(file)
	if err != nil {
		t.Fatalf("got error:\n%v\nwant:\n<nil>", err)
	}
	requireOpenFile(t, file)
}

// Checks that a pipe is rejected and closed.
func TestValidateOpenedStdinRejectsPipe(t *testing.T) {
	stdin, pipeWriter, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer stdin.Close()
	defer pipeWriter.Close()

	err = validateOpenedStdin(stdin)
	if err == nil {
		t.Fatal("got error:\n<nil>\nwant:\nunsupported file type")
	}
	requireClosedFile(t, stdin)
}

// Checks that validation returns an error for a closed input file.
func TestValidateOpenedStdinReturnsErrorForClosedFile(t *testing.T) {
	file := newTestFile(t)
	err := file.Close()
	if err != nil {
		t.Fatal(err)
	}

	err = validateOpenedStdin(file)
	if !errors.Is(err, os.ErrClosed) {
		t.Fatalf("got error:\n%v\nwant:\n%v", err, os.ErrClosed)
	}
}

// Checks that the null device is recognized.
func TestIsDevNullReturnsTrueForNullDevice(t *testing.T) {
	info, err := os.Stat(os.DevNull)
	if err != nil {
		t.Fatal(err)
	}

	if !isDevNull(info) {
		t.Fatalf("got value:\nfalse\nwant:\ntrue")
	}
}

// Checks that a regular file is not recognized as the null device.
func TestIsDevNullReturnsFalseForRegularFile(t *testing.T) {
	file := newTestFile(t)
	info, err := file.Stat()
	if err != nil {
		t.Fatal(err)
	}

	if isDevNull(info) {
		t.Fatalf("got value:\ntrue\nwant:\nfalse")
	}
}

// Checks that truncating a directory returns an error.
func TestTruncateAndRewindReturnsErrorForDirectory(t *testing.T) {
	directory, err := os.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer directory.Close()

	err = truncateAndRewind(directory)
	if !errors.Is(err, os.ErrInvalid) {
		t.Fatalf("got error:\n%v\nwant:\n%v", err, os.ErrInvalid)
	}
}

// Checks that truncation returns an error for a closed file.
func TestTruncateAndRewindReturnsErrorForClosedFile(t *testing.T) {
	file := newTestFile(t)
	err := file.Close()
	if err != nil {
		t.Fatal(err)
	}

	err = truncateAndRewind(file)
	if !errors.Is(err, os.ErrClosed) {
		t.Fatalf("got error:\n%v\nwant:\n%v", err, os.ErrClosed)
	}
}

// Checks that a truncate error leaves the file contents intact.
func TestTruncateAndRewindReturnsErrorForReadOnlyFile(t *testing.T) {
	output := newTestOutput(t)
	wantContent := "preserve"
	_, err := output.file.WriteString(wantContent)
	if err != nil {
		t.Fatal(err)
	}

	err = output.file.Close()
	if err != nil {
		t.Fatal(err)
	}

	readOnlyFile, err := os.Open(output.path)
	if err != nil {
		t.Fatal(err)
	}
	defer readOnlyFile.Close()

	err = truncateAndRewind(readOnlyFile)
	if err == nil {
		t.Fatalf("got error:\n<nil>\nwant:\ntruncate error")
	}

	data, err := os.ReadFile(output.path)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != wantContent {
		t.Fatalf("got file content:\n%q\nwant:\n%q", data, wantContent)
	}
}

// Checks that truncation clears the file and resets its position to the beginning.
func TestTruncateAndRewindTruncatesAndRewinds(t *testing.T) {
	file := newTestFile(t)
	_, err := file.WriteString("discard")
	if err != nil {
		t.Fatal(err)
	}

	err = truncateAndRewind(file)
	if err != nil {
		t.Fatalf("got error:\n%v\nwant:\n<nil>", err)
	}

	info, err := file.Stat()
	if err != nil {
		t.Fatal(err)
	}
	if info.Size() != 0 {
		t.Fatalf("got file size:\n%d\nwant:\n0", info.Size())
	}

	position, err := file.Seek(0, io.SeekCurrent)
	if err != nil {
		t.Fatal(err)
	}
	if position != 0 {
		t.Fatalf("got file position:\n%d\nwant:\n0", position)
	}
}

// Creates a temporary output file for a test.
func newTestOutput(t *testing.T) *output {
	t.Helper()

	file := newTestFile(t)

	return &output{file: file, path: file.Name()}
}

// Creates a temporary file for a test.
func newTestFile(t *testing.T) *os.File {
	t.Helper()

	file, err := os.CreateTemp(t.TempDir(), "test-*")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { file.Close() })

	return file
}

// Checks that a file is closed.
func requireClosedFile(t *testing.T, file *os.File) {
	t.Helper()

	_, err := file.Stat()
	if !errors.Is(err, os.ErrClosed) {
		t.Fatalf("got error:\n%v\nwant:\n%v", err, os.ErrClosed)
	}
}

// Checks that a file remains open.
func requireOpenFile(t *testing.T, file *os.File) {
	t.Helper()

	_, err := file.Stat()
	if err != nil {
		t.Fatalf("got error:\n%v\nwant:\n<nil>", err)
	}
}
