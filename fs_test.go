// Created by: Vladislav Punko <iam.vlad.punko@gmail.com>
// Created date: 2026-11-23

//go:build linux || darwin

package main

import (
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"syscall"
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
	if !errors.Is(err, os.ErrClosed) {
		t.Fatalf("got error:\n%v\nwant:\n%v", err, os.ErrClosed)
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
	if !errors.Is(err, os.ErrClosed) {
		t.Fatalf("got error:\n%v\nwant:\n%v", err, os.ErrClosed)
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
	if !errors.Is(err, os.ErrClosed) {
		t.Fatalf("got error:\n%v\nwant:\n%v", err, os.ErrClosed)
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
	requireErrorMessageContains(t, err, "unsupported output file type")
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

// Checks that a temporary output file remains after it is closed.
func TestOpenOutputKeepsTemporaryFileAfterClose(t *testing.T) {
	const wantDirectory = "/tmp"

	output, err := openOutput("", "stdout.*.log")
	if err != nil {
		t.Fatalf("got error:\n%v\nwant:\n<nil>", err)
	}
	path := output.path
	defer os.Remove(path)
	defer output.file.Close()

	directory := filepath.Dir(path)
	if directory != wantDirectory {
		t.Fatalf("got output directory:\n%q\nwant:\n%q", directory, wantDirectory)
	}

	err = output.file.Close()
	if err != nil {
		t.Fatal(err)
	}

	_, err = os.Stat(path)
	if err != nil {
		t.Fatalf("got error:\n%v\nwant:\n<nil>", err)
	}
}

// Checks that a temporary output creation error is returned.
func TestOpenOutputReturnsErrorForInvalidTemporaryPattern(t *testing.T) {
	path := filepath.Join("nested", "output.*.log")

	_, err := openOutput("", path)
	if err == nil {
		t.Fatal("got error:\n<nil>\nwant:\ncreate temporary file error")
	}
}

// Checks that an existing output file is opened without truncating it.
func TestOpenOutputOpensExistingFileWithoutTruncating(t *testing.T) {
	path := filepath.Join(t.TempDir(), "output")
	wantContent := "preserve"
	err := os.WriteFile(path, []byte(wantContent), 0600)
	if err != nil {
		t.Fatal(err)
	}

	output, err := openOutput(path, "")
	if err != nil {
		t.Fatalf("got error:\n%v\nwant:\n<nil>", err)
	}
	defer output.file.Close()

	content, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(content) != wantContent {
		t.Fatalf("got file content:\n%q\nwant:\n%q", content, wantContent)
	}
}

// Checks that a relative output path is returned as an absolute path.
func TestOpenOutputResolvesRelativePath(t *testing.T) {
	path := filepath.Join(t.TempDir(), "output")
	workingDirectory, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	relativePath, err := filepath.Rel(workingDirectory, path)
	if err != nil {
		t.Fatal(err)
	}

	output, err := openOutput(relativePath, "")
	if err != nil {
		t.Fatalf("got error:\n%v\nwant:\n<nil>", err)
	}
	defer output.file.Close()

	if output.path != path {
		t.Fatalf("got output path:\n%q\nwant:\n%q", output.path, path)
	}
	requireOpenFile(t, output.file)
}

// Checks that a directory is rejected as an output file.
func TestOpenOutputRejectsDirectory(t *testing.T) {
	directory := t.TempDir()

	_, err := openOutput(directory, "")
	requireErrorMessageContains(t, err, "unsupported output file type")
}

// Checks that an output file cannot be created when its parent is missing.
func TestOpenOutputReturnsErrorForMissingParent(t *testing.T) {
	path := filepath.Join(t.TempDir(), "missing", "output")

	_, err := openOutput(path, "")
	if !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("got error:\n%v\nwant:\n%v", err, os.ErrNotExist)
	}
}

// Checks that a symlink loop returns an error.
func TestOpenOutputReturnsErrorForSymlinkLoop(t *testing.T) {
	path := filepath.Join(t.TempDir(), "cycle")
	err := os.Symlink(path, path)
	if err != nil {
		t.Fatal(err)
	}

	_, err = openOutput(path, "")
	if !errors.Is(err, syscall.ELOOP) {
		t.Fatalf("got error:\n%v\nwant:\n%v", err, syscall.ELOOP)
	}
}

// Checks that a read-only output file returns a permission error.
func TestOpenOutputReturnsPermissionErrorForReadOnlyFile(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("requires a non-root user")
	}

	path := filepath.Join(t.TempDir(), "read-only")
	err := os.WriteFile(path, []byte("content"), 0400)
	if err != nil {
		t.Fatal(err)
	}

	_, err = openOutput(path, "")
	if !errors.Is(err, os.ErrPermission) {
		t.Fatalf("got error:\n%v\nwant:\n%v", err, os.ErrPermission)
	}
}

// Checks that a regular input path opens the file read-only.
func TestOpenStdinFileOpensRegularFileReadOnly(t *testing.T) {
	path := filepath.Join(t.TempDir(), "input")
	err := os.WriteFile(path, nil, 0600)
	if err != nil {
		t.Fatal(err)
	}

	stdinFile, err := openStdinFile(path)
	if err != nil {
		t.Fatalf("got error:\n%v\nwant:\n<nil>", err)
	}
	defer stdinFile.Close()

	_, err = stdinFile.Write([]byte("unexpected"))
	if !errors.Is(err, syscall.EBADF) {
		t.Fatalf("got error:\n%v\nwant:\n%v", err, syscall.EBADF)
	}
}

// Checks that the null device can be opened as stdin.
func TestOpenStdinFileAcceptsNullDevice(t *testing.T) {
	stdinFile, err := openStdinFile(os.DevNull)
	if err != nil {
		t.Fatalf("got error:\n%v\nwant:\n<nil>", err)
	}
	defer stdinFile.Close()

	requireOpenFile(t, stdinFile)
}

// Checks that a symlink to the null device can be opened as stdin.
func TestOpenStdinFileAcceptsSymlinkToNullDevice(t *testing.T) {
	path := filepath.Join(t.TempDir(), "null")
	err := os.Symlink(os.DevNull, path)
	if err != nil {
		t.Fatal(err)
	}

	stdinFile, err := openStdinFile(path)
	if err != nil {
		t.Fatalf("got error:\n%v\nwant:\n<nil>", err)
	}
	defer stdinFile.Close()

	requireOpenFile(t, stdinFile)
}

// Checks that a directory is rejected as an input file.
func TestOpenStdinFileRejectsDirectory(t *testing.T) {
	directory := t.TempDir()

	_, err := openStdinFile(directory)
	requireErrorMessageContains(t, err, "unsupported file type")
}

// Checks that a named pipe is rejected as an input file.
func TestOpenStdinFileRejectsNamedPipe(t *testing.T) {
	path := filepath.Join(t.TempDir(), "pipe")
	err := syscall.Mkfifo(path, 0600)
	if err != nil {
		t.Fatal(err)
	}

	_, err = openStdinFile(path)
	requireErrorMessageContains(t, err, "unsupported file type")
}

// Checks that a socket is rejected as an input file.
func TestOpenStdinFileRejectsSocket(t *testing.T) {
	path := filepath.Join(t.TempDir(), "socket")
	socket, err := net.Listen("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	defer socket.Close()

	_, err = openStdinFile(path)
	requireErrorMessageContains(t, err, "unsupported file type")
}

// Checks that a character device other than the null device is rejected.
func TestOpenStdinFileRejectsOtherCharacterDevice(t *testing.T) {
	path := "/dev/zero"

	_, err := openStdinFile(path)
	requireErrorMessageContains(t, err, "unsupported file type")
}

// Checks that a missing input path returns an error.
func TestOpenStdinFileReturnsErrorForMissingPath(t *testing.T) {
	path := filepath.Join(t.TempDir(), "missing", "input")

	_, err := openStdinFile(path)
	if !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("got error:\n%v\nwant:\n%v", err, os.ErrNotExist)
	}
}

// Checks that an unreadable input file returns a permission error.
func TestOpenStdinFileReturnsPermissionErrorForUnreadableFile(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("requires a non-root user")
	}

	path := filepath.Join(t.TempDir(), "unreadable")
	err := os.WriteFile(path, []byte("input"), 0)
	if err != nil {
		t.Fatal(err)
	}

	_, err = openStdinFile(path)
	if !errors.Is(err, os.ErrPermission) {
		t.Fatalf("got error:\n%v\nwant:\n%v", err, os.ErrPermission)
	}
}

// Checks that a symlink loop returns an error.
func TestOpenStdinFileReturnsErrorForSymlinkLoop(t *testing.T) {
	path := filepath.Join(t.TempDir(), "cycle")
	err := os.Symlink(path, path)
	if err != nil {
		t.Fatal(err)
	}

	_, err = openStdinFile(path)
	if !errors.Is(err, syscall.ELOOP) {
		t.Fatalf("got error:\n%v\nwant:\n%v", err, syscall.ELOOP)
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
func TestValidateOpenedStdinRejectsAndClosesPipe(t *testing.T) {
	stdin, pipeWriter, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer stdin.Close()
	defer pipeWriter.Close()

	err = validateOpenedStdin(stdin)
	requireErrorMessageContains(t, err, "unsupported file type")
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

// Checks that separate files are accepted and outputs are not shared.
func TestCheckOutputFilesAcceptsSeparateFiles(t *testing.T) {
	files := newCheckOutputFileInfos(t)

	sharedOutputs, err := checkOutputFiles(
		files.executable,
		files.stdin,
		files.stdout,
		files.stderr,
	)
	if err != nil {
		t.Fatalf("got error:\n%v\nwant:\n<nil>", err)
	}
	if sharedOutputs {
		t.Fatalf("got shared outputs:\ntrue\nwant:\nfalse")
	}
}

// Checks that shared stdout and stderr files are detected.
func TestCheckOutputFilesDetectsSharedOutputs(t *testing.T) {
	files := newCheckOutputFileInfos(t)
	files.stdout, files.stderr = newHardLinkedFileInfoPair(t)

	sharedOutputs, err := checkOutputFiles(
		files.executable,
		files.stdin,
		files.stdout,
		files.stderr,
	)
	if err != nil {
		t.Fatalf("got error:\n%v\nwant:\n<nil>", err)
	}
	if !sharedOutputs {
		t.Fatalf("got shared outputs:\nfalse\nwant:\ntrue")
	}
}

// Checks that stdin must not share a file with stdout.
func TestCheckOutputFilesRejectsStdinAliasWithStdout(t *testing.T) {
	files := newCheckOutputFileInfos(t)
	files.stdin, files.stdout = newHardLinkedFileInfoPair(t)

	_, err := checkOutputFiles(
		files.executable,
		files.stdin,
		files.stdout,
		files.stderr,
	)
	requireErrorMessageContains(
		t,
		err,
		"stdin must differ from stdout and stderr",
	)
}

// Checks that stdin must not share a file with stderr.
func TestCheckOutputFilesRejectsStdinAliasWithStderr(t *testing.T) {
	files := newCheckOutputFileInfos(t)
	files.stdin, files.stderr = newHardLinkedFileInfoPair(t)

	_, err := checkOutputFiles(
		files.executable,
		files.stdin,
		files.stdout,
		files.stderr,
	)
	requireErrorMessageContains(
		t,
		err,
		"stdin must differ from stdout and stderr",
	)
}

// Checks that stdout must not share a file with the executable.
func TestCheckOutputFilesRejectsExecutableAliasWithStdout(t *testing.T) {
	files := newCheckOutputFileInfos(t)
	files.executable, files.stdout = newHardLinkedFileInfoPair(t)

	_, err := checkOutputFiles(
		files.executable,
		files.stdin,
		files.stdout,
		files.stderr,
	)
	requireErrorMessageContains(
		t,
		err,
		"stdout and stderr must differ from executable",
	)
}

// Checks that stderr must not share a file with the executable.
func TestCheckOutputFilesRejectsExecutableAliasWithStderr(t *testing.T) {
	files := newCheckOutputFileInfos(t)
	files.executable, files.stderr = newHardLinkedFileInfoPair(t)

	_, err := checkOutputFiles(
		files.executable,
		files.stdin,
		files.stdout,
		files.stderr,
	)
	requireErrorMessageContains(
		t,
		err,
		"stdout and stderr must differ from executable",
	)
}

// Creates a temporary output file for a test.
func newTestOutput(t *testing.T) *output {
	t.Helper()

	// Create the file used as test output.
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

// Returns file information for a new temporary file.
func newTestFileInfo(t *testing.T) os.FileInfo {
	t.Helper()

	// Create the file whose information the test needs.
	file := newTestFile(t)

	info, err := file.Stat()
	if err != nil {
		t.Fatal(err)
	}

	return info
}

// Holds file information for the executable and standard streams.
type checkOutputFileInfos struct {
	executable os.FileInfo
	stdin      os.FileInfo
	stdout     os.FileInfo
	stderr     os.FileInfo
}

// Returns file information for separate files.
func newCheckOutputFileInfos(t *testing.T) checkOutputFileInfos {
	t.Helper()

	return checkOutputFileInfos{
		executable: newTestFileInfo(t),
		stdin:      newTestFileInfo(t),
		stdout:     newTestFileInfo(t),
		stderr:     newTestFileInfo(t),
	}
}

// Returns file information for two hard links to the same file.
func newHardLinkedFileInfoPair(t *testing.T) (os.FileInfo, os.FileInfo) {
	t.Helper()

	// Create the original file for the hard link.
	file := newTestFile(t)
	directory := filepath.Dir(file.Name())
	aliasPath := filepath.Join(directory, "alias")
	// Give the same file a second path for alias checks.
	err := os.Link(file.Name(), aliasPath)
	if err != nil {
		t.Fatal(err)
	}

	// Collect file information for both paths to the same file.
	aliasInfo, err := os.Stat(aliasPath)
	if err != nil {
		t.Fatal(err)
	}
	fileInfo, err := file.Stat()
	if err != nil {
		t.Fatal(err)
	}

	return fileInfo, aliasInfo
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

// Checks that an error contains the expected text.
func requireErrorMessageContains(t *testing.T, err error, want string) {
	t.Helper()

	if err != nil && strings.Contains(err.Error(), want) {
		return
	}
	t.Fatalf("got error:\n%v\nwant error containing:\n%q", err, want)
}
