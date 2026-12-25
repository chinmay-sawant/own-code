# Install

Install a prebuilt binary, build from a checkout, or use the Windows installer.

One command installs the matching prebuilt binary (Linux, WSL2, Ubuntu, or
macOS; amd64 or arm64, detected automatically) to
`$HOME/.local/bin/own-code`:

```sh
curl -fsSL https://raw.githubusercontent.com/chinmay-sawant/own-code/master/install.sh | sh
```

The installer downloads the latest GitHub Release asset and verifies its
SHA-256 against the release's `SHA256SUMS`. Set `OWN_CODE_VERSION=v0.0.1` to
pin a version. To choose another
prefix (the binary goes to `$PREFIX/bin`):

```sh
PREFIX=/usr/local curl -fsSL https://raw.githubusercontent.com/chinmay-sawant/own-code/master/install.sh | sh
```

Prefer `wget`? `wget -qO- <url> | sh` works the same.

### From this checkout

If you already have the repo, build the working tree (including uncommitted
changes) and install it without downloading a release:

```sh
./install-local.sh                      # -> ~/.local/bin/own-code
PREFIX=/usr/local ./install-local.sh    # -> /usr/local/bin/own-code
make install                            # same as the first command
```

It needs Go 1.26+. To
install an already-built binary instead of compiling:

```sh
./install-local.sh --binary ./own-code-linux-amd64
```

Manual alternative: grab your OS/arch file from the
[latest release](https://github.com/chinmay-sawant/own-code/releases/latest),
save it as `own-code` somewhere on your `PATH`, and `chmod +x` it.

Build from source instead:

```sh
git clone https://github.com/chinmay-sawant/own-code.git
cd own-code
./install-local.sh
```

### Windows

One command installs the matching prebuilt binary from the latest GitHub Release
(amd64 or arm64, detected automatically, checksum verified) into
`%USERPROFILE%\.local\bin` and adds it to your user `PATH`, so `own-code`
runs from anywhere. From CMD:

```cmd
curl -fSL -o "%TEMP%\own-code-install.bat" https://raw.githubusercontent.com/chinmay-sawant/own-code/master/install.bat && "%TEMP%\own-code-install.bat"
```

Prefer a manual download instead? Grab your architecture's exe from the
[latest release](https://github.com/chinmay-sawant/own-code/releases/latest), save it as `own-code.exe` somewhere on
your `PATH`, and run `own-code`.
