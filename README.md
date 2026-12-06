# detach-process

![build](https://github.com/vladpunko/detach-process/actions/workflows/build.yml/badge.svg)

Spawn a new process and detach it from the current interactive session.

![usage example](https://raw.githubusercontent.com/vladpunko/detach-process/master/detach.gif)

## Motivation

Use `detach` to start a command in a separate session instead of running this shell sequence:

```bash
nohup ping -c 10 google.com 1>/tmp/ping.out 2>/tmp/ping.err & disown
```

The `disown` builtin removes the background job from the shell's job list.

The equivalent `detach` command is:

```bash
detach --stdout /tmp/ping.out --stderr /tmp/ping.err -- ping -c 10 google.com
```

This makes launching commands quicker and more convenient.

## Installation

Make sure [Go](https://go.dev/) and [Make](https://www.gnu.org/software/make/) are installed. Then run the installation script:

```sh
# Step -- 1.
URL="https://raw.githubusercontent.com/vladpunko/detach-process/master/install.sh"

# Step -- 2.
curl --fail --location --show-error --silent "${URL}" | sudo sh
```

The install script defaults to `/usr/local/bin` for the binary and `/usr/local/share/man/man1` for the man page.

You can also build from source and install the binary and man page:

```sh
# Step -- 1.
git clone --depth=1 --branch=master https://github.com/vladpunko/detach-process.git

# Step -- 2.
cd ./detach-process/

# Step -- 3.
make build

# Step -- 4.
sudo mkdir -p /usr/local/bin /usr/local/share/man/man1
sudo install -m 755 "./build/detach-$(go env GOOS)-$(go env GOARCH)" /usr/local/bin/detach
sudo install -m 644 detach.1 /usr/local/share/man/man1/detach.1
```

## Uninstall

If you installed to the default paths, remove the binary and the man page:

```sh
sudo rm -f /usr/local/bin/detach /usr/local/share/man/man1/detach.1
```

If you installed to different locations, remove those files instead.

## Basic usage

Using this program starts a command in a new session and returns control to the current shell.

```sh
detach ping -c 10 google.com
```

The parent prints the process ID and the paths used for standard output and standard error:

```text
pid: 12345
stdout: "/tmp/stdout.3931103744.log"
stderr: "/tmp/stderr.4160220924.log"
```

Choose files for standard output and standard error with `--stdout` and `--stderr`:

```sh
# Step -- 1.
detach --stdout server.out --stderr server.err -- python3 -m http.server 8000

# Step -- 2.
tail -f server.out server.err
```

Use `--stdin` to read standard input from a file. Run `detach --help` to see all options.

## Contributing

Pull requests are welcome.
Please open an issue first to discuss what should be changed.

Run the tests with `make tests` and check coverage with `make coverage`.

## License

[MIT](https://choosealicense.com/licenses/mit)
