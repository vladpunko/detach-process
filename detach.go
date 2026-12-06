// Created by: Vladislav Punko <iam.vlad.punko@gmail.com>
// Created date: 2021-07-04

//go:build linux || darwin

package main

import (
	"bytes"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
)

const (
	EXIT_SUCCESS = 0
	EXIT_FAILURE = 1
)

var version = "dev"

type runArguments struct {
	command []string
	paths   paths
}

type paths struct {
	stdinPath  string
	stdoutPath string
	stderrPath string
}

// Holds an open output file and its path for the launch report.
type output struct {
	file *os.File
	path string
}

// Keeps process startup scoped to a command so its methods share one
// implementation without package-level state.
type processExecutor struct {
	Start func(
		executablePath string,
		arguments []string,
		attributes *os.ProcAttr,
	) (*os.Process, error)
}

// The main function starts the detach command.
func main() {
	// The first argument is the executable name, not a CLI option or command.
	os.Exit(runCLI(os.Args[1:]))
}

func runCLI(arguments []string) int {
	// Print the version when no arguments are given.
	if len(arguments) == 0 {
		err := writeStdout(version)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)

			return EXIT_FAILURE
		}

		return EXIT_SUCCESS
	}

	// Help counts as success. Parsing errors produce a failure status.
	parsedArguments, err := parseArguments(arguments)
	if errors.Is(err, flag.ErrHelp) {
		return EXIT_SUCCESS
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)

		return EXIT_FAILURE
	}

	// Start the requested command.
	executor := processExecutor{Start: os.StartProcess}
	err = executor.run(parsedArguments)
	// Report launch failures to stderr and return a failure status.
	if err != nil {
		fmt.Fprintln(os.Stderr, err)

		return EXIT_FAILURE
	}

	return EXIT_SUCCESS
}

// Writes to stdout without letting a broken pipe terminate the process.
func writeStdout(text string) error {
	if !signal.Ignored(syscall.SIGPIPE) {
		signals := notifySignal(syscall.SIGPIPE)
		defer signal.Stop(signals)
	}

	_, err := fmt.Fprintln(os.Stdout, text)
	return err
}

// Parses command-line arguments and returns the paths and command to run.
func parseArguments(arguments []string) (runArguments, error) {
	streamPaths := paths{stdinPath: os.DevNull}

	flags := flag.NewFlagSet("detach", flag.ContinueOnError)
	// Capture diagnostics so errors include usage without duplicate output.
	var flagOutput bytes.Buffer
	flags.SetOutput(&flagOutput)
	flags.StringVar(&streamPaths.stdinPath, "stdin", os.DevNull, "use FILE as stdin")
	flags.StringVar(&streamPaths.stdoutPath, "stdout", "", "use FILE as stdout")
	flags.StringVar(&streamPaths.stderrPath, "stderr", "", "use FILE as stderr")

	// Include the command syntax in the help output.
	flags.Usage = func() {
		fmt.Fprintln(flags.Output(), "Usage: detach [options] [--] command [arguments...]")

		flags.PrintDefaults()
	}

	// Start parsing the command-line arguments.
	err := flags.Parse(arguments)
	if err != nil {
		if errors.Is(err, flag.ErrHelp) {
			fmt.Fprint(os.Stderr, flagOutput.String())

			return runArguments{}, err
		}

		return runArguments{}, errors.New(strings.TrimSuffix(flagOutput.String(), "\n"))
	}

	command := flags.Args()
	if len(command) == 0 {
		// Return the usage text as the missing-command error.
		flags.Usage()

		return runArguments{}, errors.New(strings.TrimSuffix(flagOutput.String(), "\n"))
	}

	if streamPaths.stdinPath == "" {
		return runArguments{}, errors.New("--stdin must not be empty")
	}

	// Distinguish an explicitly empty path from an omitted output option.
	stdoutProvided := false
	stderrProvided := false
	flags.Visit(func(parsedFlag *flag.Flag) {
		switch parsedFlag.Name {
		case "stdout":
			stdoutProvided = true
		case "stderr":
			stderrProvided = true
		}
	})
	if stdoutProvided && streamPaths.stdoutPath == "" {
		return runArguments{}, errors.New("--stdout must not be empty")
	}
	if stderrProvided && streamPaths.stderrPath == "" {
		return runArguments{}, errors.New("--stderr must not be empty")
	}

	return runArguments{paths: streamPaths, command: command}, nil
}

// Starts the requested command in a new session and reports its process details.
func (executor processExecutor) run(arguments runArguments) (runErr error) {
	// Resolve the executable before preparing the command's streams.
	executablePath, err := resolveExecutable(arguments.command[0])
	if err != nil {
		return err
	}

	// Open the selected file as standard input for the program.
	err = ensureNoTrailingSeparator(arguments.paths.stdinPath)
	if err != nil {
		return fmt.Errorf("stdin: %w", err)
	}

	stdinPath, err := filepath.Abs(arguments.paths.stdinPath)
	if err != nil {
		return fmt.Errorf("stdin: %w", err)
	}

	stdinFile, err := openStdinFile(stdinPath)
	if err != nil {
		return fmt.Errorf("stdin: %w", err)
	}
	defer stdinFile.Close()

	var stdout, stderr *output
	// Close opened outputs on every return, including setup failures.
	defer func() {
		if stdout != nil {
			runErr = errors.Join(runErr, closeOutputs(stdout, stderr))
		}
	}()

	// Store the program's standard output in this file.
	stdout, err = openOutput(arguments.paths.stdoutPath, "stdout.*.log")
	if err != nil {
		return fmt.Errorf("stdout: %w", err)
	}

	// Set up the file for the program's standard error stream.
	stderr, err = openOutput(arguments.paths.stderrPath, "stderr.*.log")
	if err != nil {
		return fmt.Errorf("stderr: %w", err)
	}

	err = prepareOutputs(executablePath, stdinFile, stdout, stderr)
	if err != nil {
		return err
	}

	// Detach.
	process, err := executor.startDetachedProcess(
		executablePath,
		arguments.command,
		stdinFile,
		stdout.file,
		stderr.file,
	)
	if err != nil {
		return fmt.Errorf("start: %w", err)
	}

	pid := process.Pid

	// Release the process handle without waiting for the command to finish.
	detachErr := process.Release()

	report := fmt.Sprintf(
		"pid: %d\nstdout: %q\nstderr: %q",
		pid,
		stdout.path,
		stderr.path,
	)
	// Keep the started process running if writing the report fails.
	reportErr := writeStdout(report)
	if reportErr != nil {
		return fmt.Errorf(
			"process %d was started, but result output failed: %w",
			pid,
			errors.Join(reportErr, detachErr),
		)
	}

	return detachErr
}

// Finds the command and returns its absolute path.
func resolveExecutable(command string) (string, error) {
	err := ensureNoTrailingSeparator(command)
	if err != nil {
		return "", fmt.Errorf("command: %w", err)
	}

	path, err := exec.LookPath(command)
	if err != nil {
		return "", fmt.Errorf("command: %w", err)
	}

	path, err = filepath.Abs(path)
	if err != nil {
		return "", fmt.Errorf("command: %w", err)
	}

	return path, nil
}

// Rejects trailing separators and dot components before cleaning changes the path.
func ensureNoTrailingSeparator(path string) error {
	// Removing the final dot from a path ending in `/.` reveals its trailing separator.
	withoutTrailingDot := strings.TrimSuffix(path, ".")
	if !strings.HasSuffix(withoutTrailingDot, string(filepath.Separator)) {
		return nil
	}

	return &os.PathError{Op: "open", Path: path, Err: syscall.ENOTDIR}
}

// Opens path for reading as the command's standard input.
func openStdinFile(path string) (*os.File, error) {
	info, err := os.Stat(path)
	if err != nil {
		return nil, err
	}

	if !info.Mode().IsRegular() && !isDevNull(info) {
		return nil, fmt.Errorf("unsupported file type: %s", info.Mode().Type())
	}

	// Open stdin read-only and avoid blocking on a named pipe.
	file, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}

	err = validateOpenedStdin(file)
	if err != nil {
		return nil, err
	}
	// Restore blocking mode before passing stdin to the child.
	err = setFileBlocking(file)
	if err != nil {
		file.Close()

		return nil, err
	}

	return file, nil
}

// Clears the open-time flag so the child receives a blocking descriptor.
func setFileBlocking(file *os.File) error {
	return syscall.SetNonblock(int(file.Fd()), false)
}

func validateOpenedStdin(file *os.File) error {
	info, err := file.Stat()
	if err != nil {
		file.Close()
		return err
	}

	if !info.Mode().IsRegular() && !isDevNull(info) {
		file.Close()
		return fmt.Errorf("unsupported file type: %s", info.Mode().Type())
	}

	return nil
}

func isDevNull(info os.FileInfo) bool {
	devNullInfo, err := os.Stat(os.DevNull)
	if err != nil {
		return false
	}

	return os.SameFile(info, devNullInfo)
}

// Opens the requested output file or creates a temporary log when no path is given.
func openOutput(path string, tempNamePattern string) (*output, error) {
	if path == "" {
		file, err := os.CreateTemp("/tmp", tempNamePattern)
		if err != nil {
			return nil, err
		}

		return &output{file: file, path: file.Name()}, nil
	}
	err := ensureNoTrailingSeparator(path)
	if err != nil {
		return nil, err
	}

	absPath, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}

	// Use the original path so a regular file before `..` causes an error.
	info, err := os.Stat(path)
	if err != nil {
		// A missing output file will be created below.
		if !errors.Is(err, os.ErrNotExist) {
			return nil, err
		}
	} else if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("unsupported output file type: %s", info.Mode().Type())
	}

	// Open for writing without truncating, and avoid blocking on unsupported file types.
	file, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|syscall.O_NONBLOCK, 0600)
	if err != nil {
		return nil, err
	}

	// Recheck in case the path changed after the earlier check.
	err = validateOpenedOutput(file)
	if err != nil {
		return nil, err
	}
	// Restore blocking mode before passing the output file to the child.
	err = setFileBlocking(file)
	if err != nil {
		file.Close()

		return nil, err
	}

	outputPath, err := resolveOutputPath(path, absPath, file)
	if err != nil {
		file.Close()

		return nil, err
	}

	return &output{file: file, path: outputPath}, nil
}

// Preserves the opened file's path when cleaning would change its target.
func resolveOutputPath(path, absPath string, file *os.File) (string, error) {
	// Paths unchanged by cleaning already have a valid normalized report path.
	if filepath.Clean(path) == path {
		return absPath, nil
	}

	// Check whether the normalized path still names the file that was opened.
	openedInfo, err := file.Stat()
	if err != nil {
		return "", err
	}

	reportedInfo, err := os.Stat(absPath)
	if err == nil && os.SameFile(openedInfo, reportedInfo) {
		// Cleaning changed the path's spelling without changing its target.
		return absPath, nil
	}

	// Let the file system resolve symlinks before `..` traversal.
	if filepath.IsAbs(path) {
		return path, nil
	}

	// Prefix the working directory to preserve the `..` component.
	workingDirectory, err := os.Getwd()
	if err != nil {
		return "", err
	}

	separator := string(filepath.Separator)
	workingDirectory = strings.TrimSuffix(workingDirectory, separator)

	return workingDirectory + separator + path, nil
}

func validateOpenedOutput(file *os.File) error {
	info, err := file.Stat()
	if err != nil {
		file.Close()
		return err
	}

	// Only regular files can be used for command output.
	if !info.Mode().IsRegular() {
		file.Close()
		return fmt.Errorf("unsupported output file type: %s", info.Mode().Type())
	}

	return nil
}

// Checks and prepares output files before starting the command.
func prepareOutputs(
	executablePath string,
	stdinFile *os.File,
	stdout, stderr *output,
) error {
	executableInfo, err := os.Stat(executablePath)
	if err != nil {
		return fmt.Errorf("command: %w", err)
	}

	stdinInfo, err := stdinFile.Stat()
	if err != nil {
		return fmt.Errorf("stdin: %w", err)
	}

	stdoutInfo, err := stdout.file.Stat()
	if err != nil {
		return fmt.Errorf("stdout: %w", err)
	}

	stderrInfo, err := stderr.file.Stat()
	if err != nil {
		return fmt.Errorf("stderr: %w", err)
	}

	// Check file aliases before truncating the output files.
	sharedOutputs, err := checkOutputFiles(
		executableInfo,
		stdinInfo,
		stdoutInfo,
		stderrInfo,
	)
	if err != nil {
		return err
	}

	err = truncateAndRewind(stdout.file)
	if err != nil {
		return fmt.Errorf("stdout: %w", err)
	}

	if sharedOutputs {
		err = stderr.file.Close()
		if err != nil {
			return fmt.Errorf("stderr: %w", err)
		}
		stderr.file = stdout.file
	} else {
		err = truncateAndRewind(stderr.file)
		if err != nil {
			return fmt.Errorf("stderr: %w", err)
		}
	}

	return nil
}

// Rejects outputs that match stdin or the executable and detects shared outputs.
func checkOutputFiles(
	executableInfo, stdinInfo, stdoutInfo, stderrInfo os.FileInfo,
) (bool, error) {
	var sameAsStdout, sameAsStderr bool

	// Prevent output files from truncating regular standard input files.
	sameAsStdout = os.SameFile(stdinInfo, stdoutInfo)
	sameAsStderr = os.SameFile(stdinInfo, stderrInfo)
	if sameAsStdout || sameAsStderr {
		return false, errors.New("stdin must differ from stdout and stderr")
	}

	// Prevent output truncation from overwriting the executable.
	sameAsStdout = os.SameFile(executableInfo, stdoutInfo)
	sameAsStderr = os.SameFile(executableInfo, stderrInfo)
	if sameAsStdout || sameAsStderr {
		return false, errors.New("stdout and stderr must differ from executable")
	}

	return os.SameFile(stdoutInfo, stderrInfo), nil
}

// Truncates a regular file and rewinds it.
func truncateAndRewind(file *os.File) error {
	info, err := file.Stat()
	if err != nil {
		return err
	}

	if !info.Mode().IsRegular() {
		return fs.ErrInvalid
	}

	err = file.Truncate(0)
	if err != nil {
		return err
	}

	_, err = file.Seek(0, io.SeekStart)
	return err
}

// Starts the command in a new session while ignoring hangup signals.
func (executor processExecutor) startDetachedProcess(
	executablePath string,
	arguments []string,
	stdinFile, stdoutFile, stderrFile *os.File,
) (*os.Process, error) {
	// Remember the original handling so an existing ignore setting is preserved.
	wasSignalIgnored := signal.Ignored(syscall.SIGHUP)
	signal.Ignore(syscall.SIGHUP)

	// Start the child while hangup signals are ignored.
	process, err := executor.Start(
		executablePath,
		arguments,
		&os.ProcAttr{
			Dir: "",
			Env: nil, // inherit the parent process's environment
			Files: []*os.File{
				stdinFile,  // FD 0
				stdoutFile, // FD 1
				stderrFile, // FD 2
			},
			Sys: &syscall.SysProcAttr{
				Setsid: true, // start a new session
			},
		},
	)

	// Restore the original handling only if this function changed it.
	if !wasSignalIgnored {
		signals := notifySignal(syscall.SIGHUP)
		signal.Stop(signals)
	}

	return process, err
}

// Registers a signal notification and returns its channel for cleanup.
func notifySignal(sig os.Signal) chan os.Signal {
	// No goroutine reads this channel, so leave room for one signal.
	signals := make(chan os.Signal, 1)

	// Register the channel to temporarily change how the signal is handled.
	signal.Notify(signals, sig)

	return signals
}

func closeOutputs(stdout *output, stderr *output) error {
	// Close stdout once when stderr is absent or shares the same file.
	if stderr == nil || stderr.file == stdout.file {
		return stdout.file.Close()
	}

	return errors.Join(stdout.file.Close(), stderr.file.Close())
}
