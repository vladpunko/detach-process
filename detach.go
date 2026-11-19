// Created by: Vladislav Punko <iam.vlad.punko@gmail.com>
// Created date: 2021-07-04

//go:build linux || darwin

package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"syscall"
)

type paths struct {
	stdinPath  string
	stdoutPath string
	stderrPath string
	pidPath    string
}

// The main function starts the detach command.
func main() {
	err := run(os.Args[1:])
	if err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return
		}

		fmt.Fprintln(os.Stderr, err)

		os.Exit(1)
	}
}

// Parses the arguments and starts the requested command.
func run(args []string) error {
	options := paths{stdinPath: os.DevNull}

	flags := flag.NewFlagSet("detach", flag.ContinueOnError)
	flags.StringVar(&options.stdinPath, "stdin", os.DevNull, "use FILE as stdin")
	flags.StringVar(&options.stdoutPath, "stdout", "", "use FILE as stdout")
	flags.StringVar(&options.stderrPath, "stderr", "", "use FILE as stderr")
	flags.StringVar(&options.pidPath, "pid", "", "write process ID to FILE")

	// Start parsing the command-line arguments.
	err := flags.Parse(args)
	if err != nil {
		return err
	}

	arguments := flags.Args()
	if len(arguments) == 0 {
		return errors.New("Usage: detach [OPTIONS] [--] COMMAND [ARGS...]")
	}

	if options.stdinPath == "" {
		return errors.New("--stdin must not be empty")
	}

	// Open the selected file as standard input for the program.
	stdinFile, err := os.Open(options.stdinPath)
	if err != nil {
		return fmt.Errorf("stdin: %w", err)
	}
	defer stdinFile.Close()

	// Store the program's standard output in this file.
	stdoutFile, stdoutPath, err := openOutput(options.stdoutPath, "stdout-")
	if err != nil {
		return fmt.Errorf("stdout: %w", err)
	}
	defer stdoutFile.Close()

	// Set up the file for the program's standard error stream.
	stderrFile, stderrPath, err := openOutput(options.stderrPath, "stderr-")
	if err != nil {
		return fmt.Errorf("stderr: %w", err)
	}
	defer stderrFile.Close()

	// Preserve the process identifier file until alias checks pass.
	var pidFile *os.File
	if options.pidPath != "" {
		pidFile, err = os.OpenFile(options.pidPath, os.O_CREATE|os.O_WRONLY, 0600)
		if err != nil {
			return fmt.Errorf("pid: %w", err)
		}
		defer pidFile.Close()
	}

	// Collect file stats to detect paths that refer to the same file.
	stdinStats, err := stdinFile.Stat()
	if err != nil {
		return fmt.Errorf("stdin: %w", err)
	}
	stdoutStats, err := stdoutFile.Stat()
	if err != nil {
		return fmt.Errorf("stdout: %w", err)
	}
	stderrStats, err := stderrFile.Stat()
	if err != nil {
		return fmt.Errorf("stderr: %w", err)
	}

	// Prevent output files from truncating regular standard input files.
	if stdinStats.Mode().IsRegular() {
		sameAsStdout := os.SameFile(stdinStats, stdoutStats)
		sameAsStderr := os.SameFile(stdinStats, stderrStats)
		if sameAsStdout || sameAsStderr {
			return errors.New("stdin must differ from stdout and stderr")
		}
	}

	if pidFile != nil {
		// Prevent the process identifier file from overwriting standard stream files.
		pidStats, err := pidFile.Stat()
		if err != nil {
			return fmt.Errorf("pid: %w", err)
		}

		sameAsStdin := os.SameFile(pidStats, stdinStats)
		sameAsStdout := os.SameFile(pidStats, stdoutStats)
		sameAsStderr := os.SameFile(pidStats, stderrStats)
		if sameAsStdin || sameAsStdout || sameAsStderr {
			return errors.New("pid file must differ from stdin, stdout, and stderr")
		}
	}

	// Clear regular standard output files before starting the command.
	err = truncateAndRewind(stdoutFile)
	if err != nil {
		return fmt.Errorf("stdout: %w", err)
	}

	// Share a file offset when standard output and standard error share a file.
	sharedOutputs := os.SameFile(stdoutStats, stderrStats)
	if sharedOutputs {
		stderrFile = stdoutFile
	} else {
		err = truncateAndRewind(stderrFile)
		if err != nil {
			return fmt.Errorf("stderr: %w", err)
		}
	}

	// Set up the command to run with its arguments.
	command := exec.Command(arguments[0], arguments[1:]...)
	command.Stdin = stdinFile
	command.Stdout = stdoutFile
	command.Stderr = stderrFile
	command.SysProcAttr = &syscall.SysProcAttr{
		Setsid: true, // Isolate the command from the caller's session.
	}

	// Prevent terminal hangups from terminating the command.
	sighupWasIgnored := signal.Ignored(syscall.SIGHUP)
	signal.Ignore(syscall.SIGHUP)
	if !sighupWasIgnored {
		defer signal.Reset(syscall.SIGHUP)
	}

	err = command.Start()
	if err != nil {
		return err
	}

	// The command may start before its process identifier is recorded.
	if pidFile != nil {
		// Skip later file operations after the first failure.
		err = truncateAndRewind(pidFile)
		if err == nil {
			_, err = fmt.Fprintln(pidFile, command.Process.Pid)
		}
		if err == nil {
			err = pidFile.Close()
		}

		if err != nil {
			// Try to stop untracked processes and preserve the original error.
			syscall.Kill(-command.Process.Pid, syscall.SIGKILL)
			command.Process.Kill()
			// Reap the child so it does not remain a zombie.
			command.Wait()
			return fmt.Errorf("pid: %w (command may have started)", err)
		}
	}

	// Let the command keep running after detach exits.
	_, err = fmt.Printf(
		"PID: %d\nstdout: %q\nstderr: %q\n",
		command.Process.Pid,
		stdoutPath,
		stderrPath,
	)
	return err
}

// Open the requested output file or create a temporary one.
func openOutput(path, prefix string) (*os.File, string, error) {
	if path == "" {
		file, err := os.CreateTemp("", prefix)
		if err != nil {
			return nil, "", err
		}
		return file, file.Name(), nil
	}

	file, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY, 0600)
	return file, path, err
}

// Truncate regular files and rewind them.
// Leave devices and pipes unchanged.
func truncateAndRewind(file *os.File) error {
	fileStats, err := file.Stat()
	if err != nil {
		return err
	}

	if !fileStats.Mode().IsRegular() {
		return nil
	}

	err = file.Truncate(0)
	if err != nil {
		return err
	}

	_, err = file.Seek(0, io.SeekStart)
	return err
}
