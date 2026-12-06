#!/usr/bin/env sh

# Created by: Vladislav Punko <iam.vlad.punko@gmail.com>
# Created date: 2021-07-04

set -o errexit
set -o nounset

# Exit if this script is not run as the superuser.
if [ "$(id -u)" -ne 0 ]
then
  echo 'This program needs to be run as a superuser on the current operating system.' >&2
  # Stop this program runtime and return the exit status code.
  exit 13
fi

workdir="$(mktemp -d)"

# Removes the temporary directory when the installer exits.
_cleanup() {
  rm -f -r -- "${workdir}"
}
trap _cleanup 0
trap 'exit 129' HUP
trap 'exit 130' INT
trap 'exit 131' QUIT
trap 'exit 134' ABRT
trap 'exit 143' TERM

# Normalize the operating system name for the release archive.
os="$(uname -s | tr '[:upper:]' '[:lower:]')"
case "${os}" in
  linux)
    os=linux
    ;;
  darwin)
    os=darwin
    ;;
  *)
    echo "Unsupported operating system: ${os}" >&2
    # Stop when a release is not available for this operating system.
    exit 1
    ;;
esac

# Map the machine name to the release archive's architecture.
arch="$(uname -m)"
case "${arch}" in
  x86_64 | amd64)
    arch=amd64
    ;;
  aarch64 | arm64)
    arch=arm64
    ;;
  *)
    echo "Unsupported architecture: ${arch}" >&2
    # Stop when a release is not available for this architecture.
    exit 1
    ;;
esac

# Selects the release archive for this operating system and architecture.
archive="detach_${os}_${arch}.tar.gz"

# Downloads this archive from the latest release.
archive_url="https://github.com/vladpunko/detach-process/releases/latest/download/${archive}"
archive_path="${workdir}/${archive}"

checksums_url="https://github.com/vladpunko/detach-process/releases/latest/download/checksums.txt"
checksums_path="${workdir}/checksums.txt"

# Step -- 1.
echo "downloading ${archive}"
curl --fail \
     --location \
     --output "${archive_path}" \
     --show-error \
     --silent \
  "${archive_url}"

# Download the release checksums before installing the archive.
curl --fail \
     --location \
     --output "${checksums_path}" \
     --show-error \
     --silent \
  "${checksums_url}"

# Select the checksum entry for this platform's archive.
if ! expected_checksum="$(awk -v archive="${archive}" '
  $2 == archive {
    checksum = $1
    matches++
  }
  END {
    if (matches != 1) {
      exit 1
    }
    print checksum
  }' "${checksums_path}")"
then
  echo "Could not find a unique checksum for ${archive}." >&2
  # Stop before installation when the release checksum is missing or ambiguous.
  exit 1
fi

# Verify the archive before extracting or installing it.
if command -v sha256sum >/dev/null 2>&1
then
  actual_checksum="$(sha256sum "${archive_path}" | awk '{print $1}')"
elif command -v shasum >/dev/null 2>&1
then
  actual_checksum="$(shasum -a 256 "${archive_path}" | awk '{print $1}')"
else
  echo 'A SHA-256 checksum utility is required.' >&2
  # Stop when the archive cannot be verified on this system.
  exit 1
fi

if [ "${actual_checksum}" != "${expected_checksum}" ]
then
  echo "Checksum verification failed for ${archive}." >&2
  # Stop before extracting an archive that does not match the release checksum.
  exit 1
fi

# Extracts the downloaded archive into the temporary directory.
tar -C "${workdir}" -f "${archive_path}" -x -z

# Keep newly created directories accessible to all users.
umask 022

# Step -- 2.
echo 'installing /usr/local/bin/detach'
mkdir -p /usr/local/bin
install -m 755 "${workdir}/detach" /usr/local/bin/detach

# Step -- 3.
echo 'installing /usr/local/share/man/man1/detach.1'
mkdir -p /usr/local/share/man/man1
install -m 644 "${workdir}/detach.1" /usr/local/share/man/man1/detach.1

echo 'done'
