// Created by: Vladislav Punko <iam.vlad.punko@gmail.com>
// Created date: 2026-11-23

//go:build linux || darwin

package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"syscall"
	"testing"
)

const USAGE_LINE = "Usage: detach [options] [--] command [arguments...]"

// Checks that text is written to stdout with a trailing newline.
func TestWriteStdoutWritesLine(t *testing.T) {
	// Keep this test from changing the runner's signal setting.
	preserveSignal(t, syscall.SIGPIPE)
	file := newTestFile(t)
	useTestStdout(t, file)

	err := writeStdout("message")
	requireNoError(t, err)
	requireFileContent(t, file.Name(), "message\n")
}

// Checks that a broken pipe returns an error and leaves signal handling unchanged.
func TestWriteStdoutReturnsBrokenPipeErrorAndPreservesSignalState(t *testing.T) {
	// Restore the setting that was active before the broken-pipe check.
	preserveSignal(t, syscall.SIGPIPE)
	// Begin unignored so the write's effect on the setting is observable.
	stopIgnoringSignal(syscall.SIGPIPE)

	useBrokenPipeStdout(t)

	err := writeStdout("message")
	requireErrorIs(t, err, syscall.EPIPE)
	if signal.Ignored(syscall.SIGPIPE) {
		t.Fatal("got signal ignored:\ntrue\nwant:\nfalse")
	}
}

// Checks that an existing signal ignore setting is preserved.
func TestWriteStdoutPreservesIgnoredSignal(t *testing.T) {
	// Leave the runner's original setting intact after this check.
	preserveSignal(t, syscall.SIGPIPE)
	// Begin ignored to check that writing does not change the setting.
	signal.Ignore(syscall.SIGPIPE)

	file := newTestFile(t)
	useTestStdout(t, file)

	err := writeStdout("message")
	requireNoError(t, err)
	if !signal.Ignored(syscall.SIGPIPE) {
		t.Fatal("got signal ignored:\nfalse\nwant:\ntrue")
	}
}

// Checks that a command without stream options uses the default paths.
func TestParseArgumentsUsesDefaultPaths(t *testing.T) {
	got, err := parseArguments([]string{"program"})
	requireNoError(t, err)
	requirePath(t, got.paths.stdinPath, os.DevNull)
	requirePath(t, got.paths.stdoutPath, "")
	requirePath(t, got.paths.stderrPath, "")
}

// Checks that each stream option sets its matching path.
func TestParseArgumentsAcceptsStreamPaths(t *testing.T) {
	arguments := []string{
		"--stdin", "input",
		"--stdout", "output",
		"--stderr", "error",
		"program",
	}

	got, err := parseArguments(arguments)
	requireNoError(t, err)
	requireParsedArguments(t, got, runArguments{
		command: []string{"program"},
		paths: paths{
			stdinPath:  "input",
			stdoutPath: "output",
			stderrPath: "error",
		},
	})
}

// Checks that stream options after the command do not change output paths.
func TestParseArgumentsStopsParsingOptionsAfterCommand(t *testing.T) {
	got, err := parseArguments([]string{"program", "--stdout", "output"})
	requireNoError(t, err)
	requirePath(t, got.paths.stdoutPath, "")
}

// Checks that help after the separator is treated as a command.
func TestParseArgumentsTreatsHelpAfterSeparatorAsCommand(t *testing.T) {
	got, err := parseArguments([]string{"--", "--help"})
	requireNoError(t, err)
	requireParsedArguments(t, got, runArguments{
		command: []string{"--help"},
		paths: paths{
			stdinPath:  os.DevNull,
			stdoutPath: "",
			stderrPath: "",
		},
	})
}

// Checks that a missing command returns usage instructions.
func TestParseArgumentsReturnsUsageForMissingCommand(t *testing.T) {
	_, err := parseArguments(nil)
	requireErrorMessageContains(t, err, USAGE_LINE)
}

// Checks that a separator alone still requires a command.
func TestParseArgumentsReturnsUsageAfterSeparator(t *testing.T) {
	_, err := parseArguments([]string{"--"})
	requireErrorMessageContains(t, err, USAGE_LINE)
}

// Checks that an explicitly empty input path is rejected.
func TestParseArgumentsRejectsEmptyStdinPath(t *testing.T) {
	_, err := parseArguments([]string{"--stdin", "", "program"})
	requireErrorMessageContains(t, err, "--stdin must not be empty")
}

// Checks that an explicitly empty stdout path is rejected.
func TestParseArgumentsRejectsEmptyStdoutPath(t *testing.T) {
	_, err := parseArguments([]string{"--stdout", "", "program"})
	requireErrorMessageContains(t, err, "--stdout must not be empty")
}

// Checks that an explicitly empty stderr path is rejected.
func TestParseArgumentsRejectsEmptyStderrPath(t *testing.T) {
	_, err := parseArguments([]string{"--stderr", "", "program"})
	requireErrorMessageContains(t, err, "--stderr must not be empty")
}

// Checks that an unrecognized option returns a parse error.
func TestParseArgumentsRejectsUnknownOption(t *testing.T) {
	_, err := parseArguments([]string{"--unknown"})
	requireErrorMessageContains(t, err, "flag provided but not defined: -unknown")
}

// Checks that an option without its value returns a parse error.
func TestParseArgumentsRejectsMissingOptionValue(t *testing.T) {
	_, err := parseArguments([]string{"--stdout"})
	requireErrorMessageContains(t, err, "flag needs an argument: -stdout")
}

// Checks that help includes the usage line and every stream option.
func TestParseArgumentsPrintsHelp(t *testing.T) {
	stderr := captureTestStderr(t)

	_, err := parseArguments([]string{"--help"})
	requireErrorIs(t, err, flag.ErrHelp)

	help := readTestFile(t, stderr.Name())

	// Our usage handler must print all registered stream options.
	for _, want := range []string{USAGE_LINE, "-stdin", "-stdout", "-stderr"} {
		requireTextContains(t, help, want)
	}
}

// Checks that the command prints its version when called without arguments.
func TestRunCLIPrintsVersionWithoutArguments(t *testing.T) {
	stdout := newTestFile(t)
	useTestStdout(t, stdout)

	requireCLIExitCode(t, nil, EXIT_SUCCESS)
	requireFileContent(t, stdout.Name(), fmt.Sprintf("%s\n", version))
}

// Checks that a version output error returns a failure code.
func TestRunCLIReturnsFailureWhenVersionCannotBeWritten(t *testing.T) {
	// Restore the original signal setting after this test.
	preserveSignal(t, syscall.SIGPIPE)
	// Start unignored so a broken pipe is reported as an error.
	stopIgnoringSignal(syscall.SIGPIPE)
	useBrokenPipeStdout(t)
	stderr := captureTestStderr(t)

	requireCLIExitCode(t, nil, EXIT_FAILURE)
	requireFileContains(t, stderr.Name(), "broken pipe")
}

// Checks that help returns successfully instead of being treated as an error.
func TestRunCLIReturnsSuccessForHelp(t *testing.T) {
	stderr := captureTestStderr(t)

	requireCLIExitCode(t, []string{"--help"}, EXIT_SUCCESS)
	requireFileContains(t, stderr.Name(), USAGE_LINE)
}

// Checks that invalid arguments return a failure code and print an error.
func TestRunCLIReturnsFailureForInvalidArguments(t *testing.T) {
	stderr := captureTestStderr(t)

	requireCLIExitCode(t, []string{"--unknown"}, EXIT_FAILURE)
	requireFileContentOccurrences(t, stderr.Name(), "flag provided but not defined: -unknown", 1)
	requireFileContains(t, stderr.Name(), USAGE_LINE)
}

// Checks that a missing option value is printed once.
func TestRunCLIReturnsFailureForMissingOptionValue(t *testing.T) {
	stderr := captureTestStderr(t)

	requireCLIExitCode(t, []string{"--stdout"}, EXIT_FAILURE)
	requireFileContentOccurrences(t, stderr.Name(), "flag needs an argument: -stdout", 1)
	requireFileContains(t, stderr.Name(), USAGE_LINE)
}

// Checks that a command lookup error returns a failure code and is printed.
func TestRunCLIReturnsFailureWhenCommandIsMissing(t *testing.T) {
	missingCommand := filepath.Join(t.TempDir(), "missing")
	stderr := captureTestStderr(t)

	requireCLIExitCode(t, []string{"--", missingCommand}, EXIT_FAILURE)
	requireFileContains(t, stderr.Name(), "command:")
}

// Checks that a command starts and its process details are written to stdout.
func TestRunCLIStartsCommandAndPrintsReport(t *testing.T) {
	// Use a real no-op command to exercise the process startup path.
	commandPath, err := exec.LookPath("true")
	requireNoError(t, err)

	// Use explicit stream paths so the report can be checked against them.
	outputDirectory := t.TempDir()
	stdoutPath := filepath.Join(outputDirectory, "stdout")
	stderrPath := filepath.Join(outputDirectory, "stderr")
	arguments := []string{
		"--stdout", stdoutPath,
		"--stderr", stderrPath,
		"--", commandPath,
	}
	// Capture the CLI report separately from the command's output files.
	report := newTestFile(t)
	useTestStdout(t, report)
	stderr := captureTestStderr(t)

	requireCLIExitCode(t, arguments, EXIT_SUCCESS)
	reportContent := readTestFile(t, report.Name())
	requireTextContains(t, reportContent, "pid: ")
	requireTextContains(t, reportContent, fmt.Sprintf("stdout: %q", stdoutPath))
	requireTextContains(t, reportContent, fmt.Sprintf("stderr: %q", stderrPath))
	requireFileContent(t, stderr.Name(), "")
}

// Checks that an absolute executable path is returned unchanged.
func TestResolveExecutableReturnsAbsolutePath(t *testing.T) {
	path := newTestExecutable(t)

	got, err := resolveExecutable(path)
	requireNoError(t, err)
	requirePath(t, got, path)
}

// Checks that an executable path with a trailing separator is rejected.
func TestResolveExecutableReturnsErrorForTrailingSeparator(t *testing.T) {
	path := newTestExecutable(t) + string(filepath.Separator)

	_, err := resolveExecutable(path)
	requireErrorIs(t, err, syscall.ENOTDIR)
}

// Checks that a relative executable path is made absolute.
func TestResolveExecutableResolvesRelativePath(t *testing.T) {
	path := newTestExecutable(t)
	relativePath := relativeTestPath(t, path)

	got, err := resolveExecutable(relativePath)
	requireNoError(t, err)
	requirePath(t, got, path)
}

// Checks that a command found on the search path resolves to its absolute path.
func TestResolveExecutableFindsCommandOnPath(t *testing.T) {
	path := newTestExecutable(t)
	t.Setenv("PATH", filepath.Dir(path))

	got, err := resolveExecutable(filepath.Base(path))
	requireNoError(t, err)
	requirePath(t, got, path)
}

// Checks that a missing command returns a lookup error with command context.
func TestResolveExecutableReturnsErrorForMissingCommand(t *testing.T) {
	t.Setenv("PATH", t.TempDir())

	path, err := resolveExecutable("missing-command")
	requireErrorIs(t, err, exec.ErrNotFound)
	requireErrorMessageContains(t, err, "command:")
	requirePath(t, path, "")
}

// Checks that a command found through a relative search path is rejected.
func TestResolveExecutableRejectsCommandOnRelativeSearchPath(t *testing.T) {
	path := newTestExecutable(t)
	relativeDirectory := relativeTestPath(t, filepath.Dir(path))
	t.Setenv("PATH", relativeDirectory)
	// Enforce rejection even if the surrounding environment disables it.
	t.Setenv("GODEBUG", "execerrdot=1")

	got, err := resolveExecutable(filepath.Base(path))
	requireErrorIs(t, err, exec.ErrDot)
	requirePath(t, got, "")
}

// Checks that lookup succeeds before absolute path resolution fails after
// working directory removal.
func TestResolveExecutableReturnsErrorWhenWorkingDirectoryIsRemoved(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("Linux reports an error for a removed current directory")
	}

	executablePath := newTestExecutable(t)
	executableDirectory := filepath.Dir(executablePath)

	// Keep the executable in the parent directory so lookup can find it after
	// the working directory is removed.
	temporaryWorkingDirectory := filepath.Join(executableDirectory, "working")
	err := os.Mkdir(temporaryWorkingDirectory, 0700)
	requireNoError(t, err)
	removeCurrentWorkingDirectory(t, temporaryWorkingDirectory)

	relativeExecutablePath := filepath.Join("..", filepath.Base(executablePath))

	got, err := resolveExecutable(relativeExecutablePath)
	requireErrorMessageContains(t, err, "command:")
	requireErrorMessageContains(t, err, "getwd")
	requirePath(t, got, "")
}

// Checks that a file without execute permission returns a permission error.
func TestResolveExecutableReturnsErrorForNonExecutableFile(t *testing.T) {
	file := newTestFile(t)
	path := file.Name()

	got, err := resolveExecutable(path)
	requireErrorIs(t, err, os.ErrPermission)
	requirePath(t, got, "")
}

// Checks that a directory is rejected as an executable.
func TestResolveExecutableRejectsDirectory(t *testing.T) {
	path := t.TempDir()

	got, err := resolveExecutable(path)
	requireErrorIs(t, err, syscall.EISDIR)
	requirePath(t, got, "")
}

// Checks that stdout is closed when stderr is nil.
func TestCloseOutputsClosesStdoutWhenStderrIsNil(t *testing.T) {
	stdout := newTestOutput(t)

	err := closeOutputs(stdout, nil)
	requireNoError(t, err)
	requireClosedFile(t, stdout.file)
}

// Checks that a stdout close error is returned when stderr is nil.
func TestCloseOutputsReturnsErrorForClosedStdout(t *testing.T) {
	stdout := newTestOutput(t)
	err := stdout.file.Close()
	requireNoError(t, err)

	err = closeOutputs(stdout, nil)
	requireErrorIs(t, err, os.ErrClosed)
}

// Checks that a file shared by stdout and stderr is closed only once.
func TestCloseOutputsClosesSharedFileOnce(t *testing.T) {
	stdout := newTestOutput(t)
	stderr := &output{file: stdout.file, path: stdout.path}

	err := closeOutputs(stdout, stderr)
	requireNoError(t, err)
	requireClosedFile(t, stdout.file)
}

// Checks that stderr is closed even when closing stdout returns an error.
func TestCloseOutputsReturnsErrorAndClosesStderrWhenStdoutCloseFails(t *testing.T) {
	stdout := newTestOutput(t)
	stderr := newTestOutput(t)
	err := stdout.file.Close()
	requireNoError(t, err)

	err = closeOutputs(stdout, stderr)
	requireErrorIs(t, err, os.ErrClosed)
	requireClosedFile(t, stderr.file)
}

// Checks that stdout is closed when closing stderr returns an error.
func TestCloseOutputsReturnsErrorAndClosesStdoutWhenStderrCloseFails(t *testing.T) {
	stdout := newTestOutput(t)
	stderr := newTestOutput(t)
	err := stderr.file.Close()
	requireNoError(t, err)

	err = closeOutputs(stdout, stderr)
	requireErrorIs(t, err, os.ErrClosed)
	requireClosedFile(t, stdout.file)
}

// Checks that both close errors are returned when both outputs are already closed.
func TestCloseOutputsReturnsBothCloseErrors(t *testing.T) {
	stdout := newTestOutput(t)
	stderr := newTestOutput(t)
	err := stdout.file.Close()
	requireNoError(t, err)
	err = stderr.file.Close()
	requireNoError(t, err)

	err = closeOutputs(stdout, stderr)
	requireErrorIs(t, err, os.ErrClosed)
	requireErrorMessageContains(t, err, stdout.path)
	requireErrorMessageContains(t, err, stderr.path)
}

// Checks that separate stdout and stderr files are both closed.
func TestCloseOutputsClosesSeparateFiles(t *testing.T) {
	stdout := newTestOutput(t)
	stderr := newTestOutput(t)

	err := closeOutputs(stdout, stderr)
	requireNoError(t, err)
	requireClosedFile(t, stdout.file)
	requireClosedFile(t, stderr.file)
}

// Checks that a regular output file is accepted and remains open.
func TestValidateOpenedOutputAcceptsRegularFile(t *testing.T) {
	file := newTestFile(t)

	err := validateOpenedOutput(file)
	requireNoError(t, err)
	requireOpenFile(t, file)
}

// Checks that a directory returns an error and closes the file.
func TestValidateOpenedOutputReturnsErrorForDirectory(t *testing.T) {
	directory, err := os.Open(t.TempDir())
	requireNoError(t, err)

	err = validateOpenedOutput(directory)
	requireErrorMessageContains(t, err, "unsupported output file type")
	requireClosedFile(t, directory)
}

// Checks that validation returns an error for a closed file.
func TestValidateOpenedOutputReturnsErrorForClosedFile(t *testing.T) {
	file := newTestFile(t)
	err := file.Close()
	requireNoError(t, err)

	err = validateOpenedOutput(file)
	requireError(t, err)
}

// Checks that a temporary output file remains after it is closed.
func TestOpenOutputKeepsTemporaryFileAfterClose(t *testing.T) {
	const wantDirectory = "/tmp"

	output, err := openOutput("", "stdout.*.log")
	requireNoError(t, err)
	path := output.path
	defer os.Remove(path)

	// Close the handle before checking that the file remains on disk.
	err = output.file.Close()
	requireNoError(t, err)

	directory := filepath.Dir(path)
	if directory != wantDirectory {
		t.Fatalf("got output directory:\n%q\nwant:\n%q", directory, wantDirectory)
	}

	_, err = os.Stat(path)
	requireNoError(t, err)
}

// Checks that a temporary output file is opened in blocking mode.
func TestOpenOutputReturnsBlockingTemporaryFile(t *testing.T) {
	output, err := openOutput("", "stdout.*.log")
	requireNoError(t, err)
	defer os.Remove(output.path)
	defer output.file.Close()

	requireFileIsBlocking(t, output.file)
}

// Checks that a temporary file pattern cannot contain a path separator.
func TestOpenOutputRejectsTemporaryPatternWithPathSeparator(t *testing.T) {
	pattern := filepath.Join("nested", "output.*.log")

	_, err := openOutput("", pattern)
	requireErrorMessageContains(t, err, "pattern contains path separator")
}

// Checks that an existing output file is opened without truncating it.
func TestOpenOutputOpensExistingFileWithoutTruncating(t *testing.T) {
	path := filepath.Join(t.TempDir(), "output")
	wantContent := "preserve"
	err := os.WriteFile(path, []byte(wantContent), 0600)
	requireNoError(t, err)

	output, err := openOutput(path, "")
	requireNoError(t, err)
	defer output.file.Close()

	requireFileContent(t, path, wantContent)
}

// Checks that an output file is opened in blocking mode.
func TestOpenOutputReturnsBlockingFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "output")

	output, err := openOutput(path, "")
	requireNoError(t, err)
	defer output.file.Close()

	requireFileIsBlocking(t, output.file)
}

// Checks that a relative output path is returned as an absolute path.
func TestOpenOutputResolvesRelativePath(t *testing.T) {
	path := filepath.Join(t.TempDir(), "output")
	relativePath := relativeTestPath(t, path)

	output, err := openOutput(relativePath, "")
	requireNoError(t, err)
	defer output.file.Close()

	requirePath(t, output.path, path)
	requireOpenFile(t, output.file)
}

// Checks that an absolute output path keeps its symlink traversal in the report.
func TestOpenOutputPreservesAbsolutePathThroughSymlink(t *testing.T) {
	symlinkPath := newOutputDirectorySymlink(t)
	path := fmt.Sprintf("%s/../output", symlinkPath)

	output, err := openOutput(path, "")
	requireNoError(t, err)
	defer output.file.Close()

	writeTestFile(t, output.file, "message")
	requireFileContent(t, output.path, "message")
}

// Checks that a relative output path keeps its symlink traversal in the report.
func TestOpenOutputPreservesRelativePathThroughSymlink(t *testing.T) {
	symlinkPath := newOutputDirectorySymlink(t)
	path := fmt.Sprintf("%s/../output", relativeTestPath(t, symlinkPath))

	output, err := openOutput(path, "")
	requireNoError(t, err)
	defer output.file.Close()

	writeTestFile(t, output.file, "message")
	requireFileContent(t, output.path, "message")
}

// Checks that relative output paths fail after working directory removal.
func TestOpenOutputReturnsErrorWhenWorkingDirectoryIsRemoved(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("Linux reports an error for a removed current directory")
	}

	temporaryWorkingDirectory := t.TempDir()
	removeCurrentWorkingDirectory(t, temporaryWorkingDirectory)

	_, err := openOutput("output", "")
	requireErrorMessageContains(t, err, "getwd")
}

// Checks that a new output file has no group or other permissions.
func TestOpenOutputCreatesFileWithPrivatePermissions(t *testing.T) {
	path := filepath.Join(t.TempDir(), "output")

	output, err := openOutput(path, "")
	requireNoError(t, err)
	defer output.file.Close()

	info, err := output.file.Stat()
	requireNoError(t, err)
	permissions := info.Mode().Perm() & 0077
	if permissions != 0 {
		t.Fatalf("got group and other permissions:\n%#o\nwant:\n0", permissions)
	}
}

// Checks that a directory is rejected as an output file.
func TestOpenOutputRejectsDirectory(t *testing.T) {
	directory := t.TempDir()

	_, err := openOutput(directory, "")
	requireErrorMessageContains(t, err, "unsupported output file type")
}

// Checks that a regular file cannot act as a directory in an output path.
func TestOpenOutputRejectsPathThroughRegularFile(t *testing.T) {
	filePath := filepath.Join(t.TempDir(), "file")
	err := os.WriteFile(filePath, nil, 0600)
	requireNoError(t, err)

	// Build the path without cleaning away its regular-file component.
	path := fmt.Sprintf("%s/../output", filePath)

	_, err = openOutput(path, "")
	requireErrorIs(t, err, syscall.ENOTDIR)
}

// Checks that a named pipe is rejected as an output file.
func TestOpenOutputRejectsNamedPipe(t *testing.T) {
	path := newNamedPipePath(t)

	_, err := openOutput(path, "")
	requireErrorMessageContains(t, err, "unsupported output file type")
}

// Checks that a socket is rejected as an output file.
func TestOpenOutputRejectsSocket(t *testing.T) {
	path := newSocketPath(t)

	_, err := openOutput(path, "")
	requireErrorMessageContains(t, err, "unsupported output file type")
}

// Checks that a character device is rejected as an output file.
func TestOpenOutputRejectsCharacterDevice(t *testing.T) {
	_, err := openOutput(os.DevNull, "")
	requireErrorMessageContains(t, err, "unsupported output file type")
}

// Checks that an output file cannot be created when its parent is missing.
func TestOpenOutputReturnsErrorForMissingParent(t *testing.T) {
	path := filepath.Join(t.TempDir(), "missing", "output")

	_, err := openOutput(path, "")
	requireErrorIs(t, err, os.ErrNotExist)
}

// Checks that a symlink loop returns an error.
func TestOpenOutputReturnsErrorForSymlinkLoop(t *testing.T) {
	path := newSymlinkLoopPath(t)

	_, err := openOutput(path, "")
	requireErrorIs(t, err, syscall.ELOOP)
}

// Checks that a read-only output file returns a permission error.
func TestOpenOutputReturnsPermissionErrorForReadOnlyFile(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("requires a non-root user")
	}

	path := filepath.Join(t.TempDir(), "read-only")
	err := os.WriteFile(path, []byte("content"), 0400)
	requireNoError(t, err)

	_, err = openOutput(path, "")
	requireErrorIs(t, err, os.ErrPermission)
}

// Checks that a regular input path opens the file read-only.
func TestOpenStdinFileOpensRegularFileReadOnly(t *testing.T) {
	path := filepath.Join(t.TempDir(), "input")
	err := os.WriteFile(path, nil, 0600)
	requireNoError(t, err)

	stdinFile, err := openStdinFile(path)
	requireNoError(t, err)
	defer stdinFile.Close()

	_, err = stdinFile.Write([]byte("unexpected"))
	requireErrorIs(t, err, syscall.EBADF)
}

// Checks that a regular input file is opened in blocking mode.
func TestOpenStdinFileReturnsBlockingFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "input")
	err := os.WriteFile(path, nil, 0600)
	requireNoError(t, err)

	stdinFile, err := openStdinFile(path)
	requireNoError(t, err)
	defer stdinFile.Close()

	requireFileIsBlocking(t, stdinFile)
}

// Checks that the null device opens as blocking stdin.
func TestOpenStdinFileOpensNullDeviceInBlockingMode(t *testing.T) {
	stdinFile, err := openStdinFile(os.DevNull)
	requireNoError(t, err)
	defer stdinFile.Close()

	requireOpenFile(t, stdinFile)
	requireFileIsBlocking(t, stdinFile)
}

// Checks that a symlink to the null device can be opened as stdin.
func TestOpenStdinFileAcceptsSymlinkToNullDevice(t *testing.T) {
	path := filepath.Join(t.TempDir(), "null")
	createTestSymlink(t, path, os.DevNull)

	stdinFile, err := openStdinFile(path)
	requireNoError(t, err)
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
	path := newNamedPipePath(t)

	_, err := openStdinFile(path)
	requireErrorMessageContains(t, err, "unsupported file type")
}

// Checks that a socket is rejected as an input file.
func TestOpenStdinFileRejectsSocket(t *testing.T) {
	path := newSocketPath(t)

	_, err := openStdinFile(path)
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
	requireErrorIs(t, err, os.ErrNotExist)
}

// Checks that an unreadable input file returns a permission error.
func TestOpenStdinFileReturnsPermissionErrorForUnreadableFile(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("requires a non-root user")
	}

	path := filepath.Join(t.TempDir(), "unreadable")
	err := os.WriteFile(path, []byte("input"), 0)
	requireNoError(t, err)

	_, err = openStdinFile(path)
	requireErrorIs(t, err, os.ErrPermission)
}

// Checks that a symlink loop returns an error.
func TestOpenStdinFileReturnsErrorForSymlinkLoop(t *testing.T) {
	path := newSymlinkLoopPath(t)

	_, err := openStdinFile(path)
	requireErrorIs(t, err, syscall.ELOOP)
}

// Checks that a regular input file is accepted and remains open.
func TestValidateOpenedStdinAcceptsRegularFile(t *testing.T) {
	file := newTestFile(t)

	err := validateOpenedStdin(file)
	requireNoError(t, err)
	requireOpenFile(t, file)
}

// Checks that the null device is accepted and remains open as stdin.
func TestValidateOpenedStdinAcceptsNullDevice(t *testing.T) {
	file, err := os.Open(os.DevNull)
	requireNoError(t, err)
	defer file.Close()

	err = validateOpenedStdin(file)
	requireNoError(t, err)
	requireOpenFile(t, file)
}

// Checks that a pipe is rejected and closed.
func TestValidateOpenedStdinRejectsAndClosesPipe(t *testing.T) {
	stdin, pipeWriter, err := os.Pipe()
	requireNoError(t, err)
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
	requireNoError(t, err)

	err = validateOpenedStdin(file)
	requireError(t, err)
}

// Checks that the null device is recognized.
func TestIsDevNullReturnsTrueForNullDevice(t *testing.T) {
	info, err := os.Stat(os.DevNull)
	requireNoError(t, err)

	if !isDevNull(info) {
		t.Fatal("got value:\nfalse\nwant:\ntrue")
	}
}

// Checks that a regular file is not recognized as the null device.
func TestIsDevNullReturnsFalseForRegularFile(t *testing.T) {
	file := newTestFile(t)
	info, err := file.Stat()
	requireNoError(t, err)

	if isDevNull(info) {
		t.Fatal("got value:\ntrue\nwant:\nfalse")
	}
}

// Checks that truncating a directory returns an error.
func TestTruncateAndRewindReturnsErrorForDirectory(t *testing.T) {
	directory, err := os.Open(t.TempDir())
	requireNoError(t, err)
	defer directory.Close()

	err = truncateAndRewind(directory)
	requireErrorIs(t, err, os.ErrInvalid)
}

// Checks that truncation returns an error for a closed file.
func TestTruncateAndRewindReturnsErrorForClosedFile(t *testing.T) {
	file := newTestFile(t)
	err := file.Close()
	requireNoError(t, err)

	err = truncateAndRewind(file)
	requireError(t, err)
}

// Checks that a truncate error leaves the file contents intact.
func TestTruncateAndRewindReturnsErrorForReadOnlyFile(t *testing.T) {
	output := newTestOutput(t)
	wantContent := "preserve"
	writeTestFile(t, output.file, wantContent)
	reopenTestOutputReadOnly(t, output)

	err := truncateAndRewind(output.file)
	requireErrorMessageContains(t, err, "truncate")
	requireFileContent(t, output.path, wantContent)
}

// Checks that truncation clears the file and resets its position to the beginning.
func TestTruncateAndRewindTruncatesAndRewinds(t *testing.T) {
	file := newTestFile(t)
	writeTestFile(t, file, "discard")

	err := truncateAndRewind(file)
	requireNoError(t, err)
	requireFileContent(t, file.Name(), "")
	requireFileRewound(t, file)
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
	requireNoError(t, err)
	if sharedOutputs {
		t.Fatal("got shared outputs:\ntrue\nwant:\nfalse")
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
	requireNoError(t, err)
	if !sharedOutputs {
		t.Fatal("got shared outputs:\nfalse\nwant:\ntrue")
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

// Checks that separate outputs are truncated and rewound.
func TestPrepareOutputsTruncatesAndRewindsSeparateOutputs(t *testing.T) {
	files := newPrepareOutputsFiles(t)

	err := files.prepareOutputs()
	requireNoError(t, err)
	requireFileContent(t, files.stdout.path, "")
	requireFileContent(t, files.stderr.path, "")
	requireFileRewound(t, files.stdout.file)
	requireFileRewound(t, files.stderr.file)
}

// Checks that shared outputs discard old content and use one file handle.
func TestPrepareOutputsReusesSharedOutput(t *testing.T) {
	files := newPrepareOutputsFiles(t)
	sharedStderrFile := shareTestOutputFile(t, &files)

	err := files.prepareOutputs()
	requireNoError(t, err)
	if files.stderr.file != files.stdout.file {
		t.Fatalf(
			"got stderr file handle:\n%p\nwant:\n%p",
			files.stderr.file,
			files.stdout.file,
		)
	}
	requireClosedFile(t, sharedStderrFile)
	requireFileContent(t, files.stdout.path, "")
	requireFileRewound(t, files.stdout.file)
}

// Checks that a missing executable returns an error before truncating outputs.
func TestPrepareOutputsReturnsErrorForMissingExecutable(t *testing.T) {
	files := newPrepareOutputsFiles(t)
	files.executablePath = filepath.Join(t.TempDir(), "missing")

	err := files.prepareOutputs()
	requireErrorIs(t, err, os.ErrNotExist)
	requireErrorMessageContains(t, err, "command:")
	requireOutputsUnchanged(t, files)
}

// Checks that a closed stdin returns an error before truncating outputs.
func TestPrepareOutputsReturnsErrorForClosedStdin(t *testing.T) {
	files := newPrepareOutputsFiles(t)
	err := files.stdin.Close()
	requireNoError(t, err)

	err = files.prepareOutputs()
	requireError(t, err)
	requireErrorMessageContains(t, err, "stdin:")
	requireOutputsUnchanged(t, files)
}

// Checks that a closed stdout returns an error before truncating outputs.
func TestPrepareOutputsReturnsErrorForClosedStdout(t *testing.T) {
	files := newPrepareOutputsFiles(t)
	err := files.stdout.file.Close()
	requireNoError(t, err)

	err = files.prepareOutputs()
	requireError(t, err)
	requireErrorMessageContains(t, err, "stdout:")
	requireOutputsUnchanged(t, files)
}

// Checks that a closed stderr returns an error before truncating outputs.
func TestPrepareOutputsReturnsErrorForClosedStderr(t *testing.T) {
	files := newPrepareOutputsFiles(t)
	err := files.stderr.file.Close()
	requireNoError(t, err)

	err = files.prepareOutputs()
	requireError(t, err)
	requireErrorMessageContains(t, err, "stderr:")
	requireOutputsUnchanged(t, files)
}

// Checks that an output alias is rejected before truncating either output.
func TestPrepareOutputsRejectsAliasBeforeTruncating(t *testing.T) {
	files := newPrepareOutputsFiles(t)
	files.executablePath = files.stdout.path

	err := files.prepareOutputs()
	requireErrorMessageContains(t, err, "stdout and stderr must differ from executable")
	requireOutputsUnchanged(t, files)
}

// Checks that a stdout truncate error is returned with its stream name.
func TestPrepareOutputsReturnsStdoutTruncateError(t *testing.T) {
	files := newPrepareOutputsFiles(t)
	reopenTestOutputReadOnly(t, files.stdout)

	err := files.prepareOutputs()
	requireErrorMessageContains(t, err, "stdout: truncate")
	requireOutputsUnchanged(t, files)
}

// Checks that a stderr truncate error is returned after stdout is truncated.
func TestPrepareOutputsReturnsStderrTruncateError(t *testing.T) {
	files := newPrepareOutputsFiles(t)
	reopenTestOutputReadOnly(t, files.stderr)

	err := files.prepareOutputs()
	requireErrorMessageContains(t, err, "stderr: truncate")
	requireFileContent(t, files.stdout.path, "")
	requireFileContent(t, files.stderr.path, "stderr")
}

// Checks that a missing command is returned before opening its streams.
func TestRunReturnsErrorForMissingCommand(t *testing.T) {
	arguments := newRunArguments(t)
	arguments.command = []string{filepath.Join(t.TempDir(), "missing")}

	err := (processExecutor{}).run(arguments)

	requireErrorIs(t, err, os.ErrNotExist)
	_, err = os.Stat(arguments.paths.stdoutPath)
	requireErrorIs(t, err, os.ErrNotExist)
	_, err = os.Stat(arguments.paths.stderrPath)
	requireErrorIs(t, err, os.ErrNotExist)
}

// Checks that a missing stdin file returns an error.
func TestRunReturnsErrorForMissingStdin(t *testing.T) {
	arguments := newRunArguments(t)
	arguments.paths.stdinPath = filepath.Join(t.TempDir(), "missing")

	err := (processExecutor{}).run(arguments)

	requireErrorIs(t, err, os.ErrNotExist)
	requireErrorMessageContains(t, err, "stdin:")
}

// Checks that a trailing separator on stdin is rejected.
func TestRunReturnsErrorForStdinPathWithTrailingSeparator(t *testing.T) {
	arguments := newRunArguments(t)
	stdinPath := arguments.paths.stdinPath
	arguments.paths.stdinPath = stdinPath + string(filepath.Separator)

	err := (processExecutor{}).run(arguments)

	requireStreamPathError(t, err, "stdin")
}

// Checks that a trailing separator on stdout is rejected.
func TestRunReturnsErrorForStdoutPathWithTrailingSeparator(t *testing.T) {
	arguments := newRunArguments(t)
	stdoutPath := arguments.paths.stdoutPath
	wantContent := "preserve"
	arguments.paths.stdoutPath = newTrailingFilePath(t, stdoutPath, wantContent)

	err := (processExecutor{}).run(arguments)

	requireStreamPathError(t, err, "stdout")
	requireFileContent(t, stdoutPath, wantContent)
}

// Checks that a trailing separator on stderr is rejected.
func TestRunReturnsErrorForStderrPathWithTrailingSeparator(t *testing.T) {
	arguments := newRunArguments(t)
	stderrPath := arguments.paths.stderrPath
	wantContent := "preserve"
	arguments.paths.stderrPath = newTrailingFilePath(t, stderrPath, wantContent)

	err := (processExecutor{}).run(arguments)

	requireStreamPathError(t, err, "stderr")
	requireFileContent(t, stderrPath, wantContent)
}

// Checks that a stdout path ending in `/.` is rejected without truncation.
func TestRunReturnsErrorForStdoutPathEndingInDot(t *testing.T) {
	arguments := newRunArguments(t)
	stdoutPath := arguments.paths.stdoutPath
	wantContent := "preserve"
	pathWithSeparator := newTrailingFilePath(t, stdoutPath, wantContent)
	arguments.paths.stdoutPath = fmt.Sprintf("%s.", pathWithSeparator)

	err := (processExecutor{}).run(arguments)

	requireStreamPathError(t, err, "stdout")
	requireFileContent(t, stdoutPath, wantContent)
}

// Checks that a relative stdin path fails when its working directory has been removed.
// Linux reports an error when resolving the current directory in this case.
func TestRunReturnsErrorWhenWorkingDirectoryIsRemoved(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("Linux reports an error for a removed current directory")
	}

	arguments := newRunArguments(t)
	arguments.paths.stdinPath = "input"

	temporaryWorkingDirectory := t.TempDir()
	removeCurrentWorkingDirectory(t, temporaryWorkingDirectory)

	err := (processExecutor{}).run(arguments)
	requireErrorMessageContains(t, err, "stdin:")
	requireErrorMessageContains(t, err, "getwd")
}

// Checks that a non-file stdout path returns an error.
func TestRunReturnsErrorForInvalidStdout(t *testing.T) {
	arguments := newRunArguments(t)
	arguments.paths.stdoutPath = t.TempDir()

	err := (processExecutor{}).run(arguments)
	requireErrorMessageContains(t, err, "stdout:")
	requireErrorMessageContains(t, err, "unsupported output file type")
}

// Checks that a stderr setup error is returned.
func TestRunReturnsErrorForInvalidStderr(t *testing.T) {
	arguments := newRunArguments(t)
	arguments.paths.stderrPath = t.TempDir()

	err := (processExecutor{}).run(arguments)
	requireErrorMessageContains(t, err, "stderr:")
	requireErrorMessageContains(t, err, "unsupported output file type")
}

// Checks that an output alias error is returned before starting the process.
func TestRunReturnsErrorForOutputAlias(t *testing.T) {
	arguments := newRunArguments(t)
	arguments.paths.stdoutPath = arguments.command[0]

	err := (processExecutor{}).run(arguments)
	requireErrorMessageContains(t, err, "stdout and stderr must differ from executable")
}

// Checks that a process start error is returned with its context.
func TestRunReturnsStartError(t *testing.T) {
	arguments := newRunArguments(t)

	// Use a distinct error to identify the process start failure.
	startErr := errors.New("process start error")
	executor := processExecutor{
		Start: func(string, []string, *os.ProcAttr) (*os.Process, error) {
			return nil, startErr
		},
	}

	err := executor.run(arguments)
	requireErrorIs(t, err, startErr)
	requireErrorMessageContains(t, err, "start:")
}

// Checks that a started process is released and its report is written.
func TestRunReleasesProcessAndWritesReport(t *testing.T) {
	arguments := newRunArguments(t)

	// Capture the report written to stdout.
	stdout := newTestFile(t)
	useTestStdout(t, stdout)

	process, executor := createCurrentProcessExecutor(t)
	// Keep the PID before the process handle is released.
	pid := process.Pid

	err := executor.run(arguments)

	requireNoError(t, err)
	if process.Pid != -1 {
		t.Fatalf("got process ID after release:\n%d\nwant:\n-1", process.Pid)
	}

	wantReport := fmt.Sprintf(
		"pid: %d\nstdout: %q\nstderr: %q\n",
		pid,
		arguments.paths.stdoutPath,
		arguments.paths.stderrPath,
	)
	requireFileContent(t, stdout.Name(), wantReport)
}

// Checks that a report write error is returned after the process starts.
func TestRunReturnsReportWriteError(t *testing.T) {
	arguments := newRunArguments(t)
	// Restore the runner's signal setting after this test.
	preserveSignal(t, syscall.SIGPIPE)
	// Keep it ignored so the failed pipe write is returned to the caller.
	signal.Ignore(syscall.SIGPIPE)
	useBrokenPipeStdout(t)
	// The executor returns the handle, so this check does not need it separately.
	_, executor := createCurrentProcessExecutor(t)

	err := executor.run(arguments)
	requireErrorIs(t, err, syscall.EPIPE)
	requireErrorMessageContains(t, err, "result output failed")
}

// Checks that the process start function receives the command and attributes.
func TestStartDetachedProcessPassesCommandAndAttributes(t *testing.T) {
	// Set up the streams, command, and expected process attributes.
	stdinFile := newTestFile(t)
	stdoutFile := newTestFile(t)
	stderrFile := newTestFile(t)

	executablePath := "program"
	arguments := []string{executablePath, "argument"}
	wantAttributes := &os.ProcAttr{
		Files: []*os.File{
			stdinFile,
			stdoutFile,
			stderrFile,
		},
		Sys: &syscall.SysProcAttr{Setsid: true},
	}

	// Record the request without launching a child process.
	var gotExecutablePath string
	var gotArguments []string
	var gotAttributes *os.ProcAttr
	executor := processExecutor{
		Start: func(
			executablePath string,
			arguments []string,
			attributes *os.ProcAttr,
		) (*os.Process, error) {
			gotExecutablePath = executablePath
			gotArguments = arguments
			gotAttributes = attributes

			return nil, nil
		},
	}

	// Preserve the original setting because startup changes it temporarily.
	preserveSignal(t, syscall.SIGHUP)

	_, err := executor.startDetachedProcess(
		executablePath,
		arguments,
		stdinFile,
		stdoutFile,
		stderrFile,
	)
	requireNoError(t, err)

	// Check the request passed to the starter.
	if gotExecutablePath != executablePath {
		t.Fatalf("got executable path:\n%q\nwant:\n%q", gotExecutablePath, executablePath)
	}
	if !reflect.DeepEqual(gotArguments, arguments) {
		t.Fatalf("got command arguments:\n%q\nwant:\n%q", gotArguments, arguments)
	}
	if !reflect.DeepEqual(gotAttributes, wantAttributes) {
		t.Fatalf(
			"got process attributes:\n%#v\nwant:\n%#v",
			gotAttributes,
			wantAttributes,
		)
	}
}

// Checks that the ignore setting is enabled only while the process starts.
func TestStartDetachedProcessIgnoresSignalDuringStart(t *testing.T) {
	// Return to the runner's original setting when the test ends.
	preserveSignal(t, syscall.SIGHUP)
	// Begin unignored so the callback can observe the temporary setting.
	stopIgnoringSignal(syscall.SIGHUP)
	var signalIgnoredDuringStart bool
	executor := processExecutor{
		Start: func(string, []string, *os.ProcAttr) (*os.Process, error) {
			// Capture the ignore setting while the start call is in progress.
			signalIgnoredDuringStart = signal.Ignored(syscall.SIGHUP)

			return nil, nil
		},
	}

	_, err := executor.startDetachedProcess("", nil, nil, nil, nil)
	requireNoError(t, err)
	if !signalIgnoredDuringStart {
		t.Fatal("got signal ignored during start:\nfalse\nwant:\ntrue")
	}
	if signal.Ignored(syscall.SIGHUP) {
		t.Fatal("got signal ignored after start:\ntrue\nwant:\nfalse")
	}
}

// Checks that an existing signal ignore setting survives process startup.
func TestStartDetachedProcessPreservesIgnoredSignal(t *testing.T) {
	// Keep this setup from affecting later tests.
	preserveSignal(t, syscall.SIGHUP)
	// Begin ignored to check that startup leaves the existing setting alone.
	signal.Ignore(syscall.SIGHUP)
	executor := processExecutor{
		Start: func(string, []string, *os.ProcAttr) (*os.Process, error) {
			return nil, nil
		},
	}

	_, err := executor.startDetachedProcess("", nil, nil, nil, nil)
	requireNoError(t, err)
	if !signal.Ignored(syscall.SIGHUP) {
		t.Fatal("got signal ignored after start:\nfalse\nwant:\ntrue")
	}
}

// Checks that a process start error is returned and signal handling is restored.
func TestStartDetachedProcessReturnsStartErrorAndRestoresSignal(t *testing.T) {
	// Restore the initial setting even if the starter returns an error.
	preserveSignal(t, syscall.SIGHUP)
	// Begin unignored to verify that the error path restores that state.
	stopIgnoringSignal(syscall.SIGHUP)
	startErr := errors.New("process start error")
	executor := processExecutor{
		Start: func(string, []string, *os.ProcAttr) (*os.Process, error) {
			return nil, startErr
		},
	}

	_, err := executor.startDetachedProcess("", nil, nil, nil, nil)
	requireErrorIs(t, err, startErr)
	if signal.Ignored(syscall.SIGHUP) {
		t.Fatal("got signal ignored after start:\ntrue\nwant:\nfalse")
	}
}

// Creates a temporary output file for a test.
func newTestOutput(t *testing.T) *output {
	t.Helper()

	// Create the file used as test output.
	file := newTestFile(t)

	return &output{file: file, path: file.Name()}
}

// Keeps the files together so each test can change only the relevant one.
type prepareOutputsFiles struct {
	executablePath string
	stdin          *os.File
	stdout         *output
	stderr         *output
}

func (files prepareOutputsFiles) prepareOutputs() error {
	return prepareOutputs(
		files.executablePath,
		files.stdin,
		files.stdout,
		files.stderr,
	)
}

// Creates separate files for preparing command outputs.
func newPrepareOutputsFiles(t *testing.T) prepareOutputsFiles {
	t.Helper()

	executable := newTestFile(t)
	stdin := newTestFile(t)
	stdout := newTestOutput(t)
	stderr := newTestOutput(t)

	writeTestFile(t, stdout.file, "stdout")
	writeTestFile(t, stderr.file, "stderr")

	return prepareOutputsFiles{
		executablePath: executable.Name(),
		stdin:          stdin,
		stdout:         stdout,
		stderr:         stderr,
	}
}

// Creates valid inputs and separate output paths for a run test.
func newRunArguments(t *testing.T) runArguments {
	t.Helper()

	executablePath := newTestExecutable(t)
	stdinFile := newTestFile(t)
	outputDirectory := t.TempDir()

	return runArguments{
		command: []string{executablePath},
		paths: paths{
			stdinPath:  stdinFile.Name(),
			stdoutPath: filepath.Join(outputDirectory, "stdout"),
			stderrPath: filepath.Join(outputDirectory, "stderr"),
		},
	}
}

// Returns the current process and an executor that uses its handle.
func createCurrentProcessExecutor(t *testing.T) (*os.Process, processExecutor) {
	t.Helper()

	// Use this process handle so the executor does not start a child process.
	process, err := os.FindProcess(os.Getpid())
	requireNoError(t, err)
	executor := processExecutor{
		Start: func(string, []string, *os.ProcAttr) (*os.Process, error) {
			return process, nil
		},
	}

	return process, executor
}

// Checks that neither output was truncated.
func requireOutputsUnchanged(t *testing.T, files prepareOutputsFiles) {
	t.Helper()

	requireFileContent(t, files.stdout.path, "stdout")
	requireFileContent(t, files.stderr.path, "stderr")
}

// Makes stdout and stderr refer to the same file through separate handles.
func shareTestOutputFile(t *testing.T, files *prepareOutputsFiles) *os.File {
	t.Helper()

	err := files.stderr.file.Close()
	requireNoError(t, err)

	// Give stderr its own handle so closing it does not close stdout.
	sharedStderrFile, err := os.OpenFile(files.stdout.path, os.O_WRONLY, 0)
	requireNoError(t, err)
	t.Cleanup(func() { sharedStderrFile.Close() })

	files.stderr.file = sharedStderrFile
	files.stderr.path = files.stdout.path

	return sharedStderrFile
}

// Writes test content to a file.
func writeTestFile(t *testing.T, file *os.File, content string) {
	t.Helper()

	_, err := file.WriteString(content)
	requireNoError(t, err)
}

// Reads a test file and fails if it cannot be read.
func readTestFile(t *testing.T, path string) string {
	t.Helper()

	content, err := os.ReadFile(path)
	requireNoError(t, err)
	return string(content)
}

// Checks the content stored at a path.
func requireFileContent(t *testing.T, path, want string) {
	t.Helper()

	got := readTestFile(t, path)
	if got != want {
		t.Fatalf("got file content:\n%q\nwant:\n%q", got, want)
	}
}

// Checks that a file contains the expected text.
func requireFileContains(t *testing.T, path, want string) {
	t.Helper()

	content := readTestFile(t, path)
	requireTextContains(t, content, want)
}

// Checks how many times a file contains the expected text.
func requireFileContentOccurrences(t *testing.T, path, text string, want int) {
	t.Helper()

	content := readTestFile(t, path)
	got := strings.Count(content, text)
	if got != want {
		t.Fatalf("got occurrence count:\n%d\nwant:\n%d", got, want)
	}
}

// Checks that the command returns the expected exit code.
func requireCLIExitCode(t *testing.T, arguments []string, want int) {
	t.Helper()

	got := runCLI(arguments)
	if got != want {
		t.Fatalf("got exit code:\n%d\nwant:\n%d", got, want)
	}
}

// Checks that the next read or write starts at the beginning of a file.
func requireFileRewound(t *testing.T, file *os.File) {
	t.Helper()

	position, err := file.Seek(0, io.SeekCurrent)
	requireNoError(t, err)
	if position != 0 {
		t.Fatalf("got file position:\n%d\nwant:\n0", position)
	}
}

// Replaces an output's writable file handle with a read-only one.
func reopenTestOutputReadOnly(t *testing.T, output *output) {
	t.Helper()

	err := output.file.Close()
	requireNoError(t, err)

	readOnlyFile, err := os.Open(output.path)
	requireNoError(t, err)
	t.Cleanup(func() { readOnlyFile.Close() })

	// Use the read-only handle to make truncation fail.
	output.file = readOnlyFile
}

// Creates a temporary file for a test.
func newTestFile(t *testing.T) *os.File {
	t.Helper()

	file, err := os.CreateTemp(t.TempDir(), "test-*")
	requireNoError(t, err)
	t.Cleanup(func() { file.Close() })

	return file
}

// Creates a file with execute permission for command lookup tests.
func newTestExecutable(t *testing.T) string {
	t.Helper()

	file := newTestFile(t)
	err := file.Chmod(0700)
	requireNoError(t, err)

	return file.Name()
}

// Returns a path relative to the test process's working directory.
func relativeTestPath(t *testing.T, path string) string {
	t.Helper()

	workingDirectory, err := os.Getwd()
	requireNoError(t, err)
	relativePath, err := filepath.Rel(workingDirectory, path)
	requireNoError(t, err)

	return relativePath
}

// Removes the current directory and restores it during cleanup.
func removeCurrentWorkingDirectory(t *testing.T, temporaryWorkingDirectory string) {
	t.Helper()

	// Save the current directory so cleanup can restore it.
	previousWorkingDirectory, err := os.Getwd()
	requireNoError(t, err)

	// Change directories and restore the original location when the test ends.
	err = os.Chdir(temporaryWorkingDirectory)
	requireNoError(t, err)
	t.Cleanup(func() {
		requireNoError(t, os.Chdir(previousWorkingDirectory))
	})

	err = os.Remove(temporaryWorkingDirectory)
	requireNoError(t, err)
}

// Creates a named pipe for a file type check.
func newNamedPipePath(t *testing.T) string {
	t.Helper()

	path := filepath.Join(t.TempDir(), "pipe")
	err := syscall.Mkfifo(path, 0600)
	requireNoError(t, err)

	return path
}

// Creates a socket for a file type check.
func newSocketPath(t *testing.T) string {
	t.Helper()

	// Use a short directory path to stay within the socket path length limit.
	directory, err := os.MkdirTemp("/tmp", "detach-sock-")
	requireNoError(t, err)
	t.Cleanup(func() {
		err := os.RemoveAll(directory)
		requireNoError(t, err)
	})

	path := filepath.Join(directory, "socket")
	socket, err := net.Listen("unix", path)
	requireNoError(t, err)
	t.Cleanup(func() { socket.Close() })

	return path
}

// Creates a symbolic link that points to itself.
func newSymlinkLoopPath(t *testing.T) string {
	t.Helper()

	path := filepath.Join(t.TempDir(), "cycle")
	return createTestSymlink(t, path, path)
}

// Creates a symlink and returns its path.
func createTestSymlink(t *testing.T, path, target string) string {
	t.Helper()

	err := os.Symlink(target, path)
	requireNoError(t, err)

	return path
}

// Creates a symlink whose parent traversal reaches a different directory.
func newOutputDirectorySymlink(t *testing.T) string {
	t.Helper()

	directory := t.TempDir()
	// The nested target makes `..` reach parent after the link is followed.
	symlinkTarget := filepath.Join(directory, "parent", "child")
	err := os.MkdirAll(symlinkTarget, 0700)
	requireNoError(t, err)

	// Place the link beside parent so cleaning selects the link's parent directory.
	symlinkPath := filepath.Join(directory, "link")
	return createTestSymlink(t, symlinkPath, symlinkTarget)
}

// Returns file information for a new temporary file.
func newTestFileInfo(t *testing.T) os.FileInfo {
	t.Helper()

	// Create the file whose information the test needs.
	file := newTestFile(t)

	info, err := file.Stat()
	requireNoError(t, err)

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
	requireNoError(t, err)

	// Collect file information for both paths to the same file.
	aliasInfo, err := os.Stat(aliasPath)
	requireNoError(t, err)
	fileInfo, err := file.Stat()
	requireNoError(t, err)

	return fileInfo, aliasInfo
}

// Checks that a file is closed.
func requireClosedFile(t *testing.T, file *os.File) {
	t.Helper()

	_, err := file.Stat()
	requireError(t, err)
}

// Checks that the parsed command and stream paths match.
func requireParsedArguments(t *testing.T, got, want runArguments) {
	t.Helper()

	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got arguments:\n%#v\nwant:\n%#v", got, want)
	}
}

// Checks that an error matches the expected cause.
func requireErrorIs(t *testing.T, err, want error) {
	t.Helper()

	if !errors.Is(err, want) {
		t.Fatalf("got error:\n%v\nwant:\n%v", err, want)
	}
}

// Checks that a path matches the expected path.
func requirePath(t *testing.T, got, want string) {
	t.Helper()

	if got != want {
		t.Fatalf("got path:\n%q\nwant:\n%q", got, want)
	}
}

// Checks that an operation returned no error.
func requireNoError(t *testing.T, err error) {
	t.Helper()

	if err != nil {
		t.Fatalf("got error:\n%v\nwant:\n<nil>", err)
	}
}

// Checks that an operation returned an error.
func requireError(t *testing.T, err error) {
	t.Helper()

	if err == nil {
		t.Fatal("got error:\n<nil>\nwant:\nan error")
	}
}

// Checks that a file remains open.
func requireOpenFile(t *testing.T, file *os.File) {
	t.Helper()

	_, err := file.Stat()
	requireNoError(t, err)
}

// Checks that a file is opened in blocking mode.
func requireFileIsBlocking(t *testing.T, file *os.File) {
	t.Helper()

	// Read the file status flags from the descriptor.
	flags, _, errno := syscall.Syscall(
		syscall.SYS_FCNTL,
		file.Fd(),
		syscall.F_GETFL,
		0,
	)
	if errno != 0 {
		t.Fatalf("got error:\n%v\nwant:\n<nil>", errno)
	}
	if flags&uintptr(syscall.O_NONBLOCK) != 0 {
		t.Fatal("file was opened in nonblocking mode, want blocking mode")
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

// Checks that text contains the expected part.
func requireTextContains(t *testing.T, got, want string) {
	t.Helper()

	if !strings.Contains(got, want) {
		t.Fatalf("got text:\n%q\nwant containing:\n%q", got, want)
	}
}

// Routes stdout to a test file and restores it afterward.
func useTestStdout(t *testing.T, file *os.File) {
	t.Helper()

	previousStdout := os.Stdout
	os.Stdout = file
	t.Cleanup(func() { os.Stdout = previousStdout })
}

// Redirects stdout to a pipe writer and closes its reader.
func useBrokenPipeStdout(t *testing.T) {
	t.Helper()

	reader, writer, err := os.Pipe()
	requireNoError(t, err)
	t.Cleanup(func() { writer.Close() })

	// Close the reader so writes to stdout fail.
	err = reader.Close()
	requireNoError(t, err)
	useTestStdout(t, writer)
}

// Captures stderr in a test file and restores it afterward.
func captureTestStderr(t *testing.T) *os.File {
	t.Helper()

	file := newTestFile(t)
	previousStderr := os.Stderr
	os.Stderr = file
	t.Cleanup(func() { os.Stderr = previousStderr })

	return file
}

// Restores a signal's original ignore setting after a test.
func preserveSignal(t *testing.T, sig os.Signal) {
	t.Helper()

	wasIgnored := signal.Ignored(sig)
	t.Cleanup(func() {
		if wasIgnored {
			signal.Ignore(sig)
			return
		}
		stopIgnoringSignal(sig)
	})
}

// Stops ignoring a signal by briefly registering a notification.
func stopIgnoringSignal(sig os.Signal) {
	// No goroutine reads this channel, so leave room for one signal.
	signals := make(chan os.Signal, 1)

	// Briefly register notifications to undo the ignore setting.
	signal.Notify(signals, sig)
	signal.Stop(signals)
}

// Creates a file with content and returns its path with a trailing separator.
func newTrailingFilePath(t *testing.T, path, content string) string {
	t.Helper()

	err := os.WriteFile(path, []byte(content), 0600)
	requireNoError(t, err)

	return path + string(filepath.Separator)
}

// Checks that the error identifies the affected stream and cause.
func requireStreamPathError(t *testing.T, err error, stream string) {
	t.Helper()

	requireErrorIs(t, err, syscall.ENOTDIR)
	requireErrorMessageContains(t, err, fmt.Sprintf("%s:", stream))
}
