# The mallorn TinyGo fork

This checkout is the TinyGo toolchain every mallorn firmware is built with:
the upstream release TinyGo ships, plus a short stack of patches that
upstream does not carry yet. A firmware build takes the compiler binary from
Homebrew and the runtime, the `machine` package, the linker scripts and the
target definitions from this tree.

The fork follows the model of the GopherJS fork, whose map is
`~/git/gopherjs/ui5deploy/GopherJS.md`: a fork on GitHub, the latest upstream
release plus one commit per patch, rebased onto each new upstream release.
A packaged build of the fork, as GopherJS has through mbuilder, does not
exist; a build points the Homebrew compiler at this tree instead, as
[How a build uses the fork](#how-a-build-uses-the-fork) describes.

## Where the fork lives

| What                  | Where                                                                                                          |
|-----------------------|----------------------------------------------------------------------------------------------------------------|
| Fork                  | `https://github.com/mkke/tinygo`, remote `origin`; pushes go to `git@github.com:mkke/tinygo.git`, its push URL |
| Upstream              | `https://github.com/tinygo-org/tinygo`, remote `upstream`                                                      |
| Checkout              | `/Users/ms/git/tinygo`                                                                                         |
| Branch with the stack | `master`, the upstream release tag plus one commit per patch                                                   |
| Upstream development  | `dev`, upstream's branch as the fork was created; not built from                                               |
| Compiler binary       | `/opt/homebrew/opt/tinygo/libexec/tinygo`, from the Homebrew formula `tinygo`                                  |
| This document         | `MallornFork.md` in the checkout, imported by its `CLAUDE.md`                                                  |

`master` is not upstream's `dev` branch. Upstream releases from tags, and the
Homebrew compiler is built from a release tag, so the stack sits on that tag.

## The patch stack

Every patch is one commit on `master`, above the release tag. The table is
the record of the stack: a change to a patch updates its row in the same
commit.

| Patch                                          | Files                                                                                                                | What it does                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                 | State     |
|------------------------------------------------|----------------------------------------------------------------------------------------------------------------------|----------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------|-----------|
| This document and `CLAUDE.md`                  | `MallornFork.md`, `CLAUDE.md`                                                                                        | Records how the fork is built, used and updated.                                                                                                                                                                                                                                                                                                                                                                                                                                                                                             | committed |
| ESP32-S3 idle wait with `waiti`                | `src/runtime/runtime_esp32s3.go`                                                                                     | `sleepTicks` halts the CPU with `waiti` until the next interrupt instead of polling the clock, without the `cores` scheduler only. Upstream polls, so the CPU runs at full load.                                                                                                                                                                                                                                                                                                                                                             | committed |
| Start from a bootloader slot                   | `src/device/esp/esp32s3.S`, `targets/esp32s3.ld`                                                                     | With `--defsym=__slot_boot=1`, the linker places read-only data at offset 0x20 of its page with 256 bytes left free for an ESP-IDF app description, and the startup code keeps the code and read-only-data pages the ESP-IDF second-stage bootloader mapped. Such an ELF file is converted into an app image outside TinyGo. `--defsym=__flash_region_start` and `__flash_region_end` place `machine.Flash` at a fixed flash range. Without them the image starts as upstream's does.                                                        | committed |
| RTC slow memory that a reset keeps             | `targets/esp32s3.ld`                                                                                                 | Declares the 8 KiB of RTC slow memory at 0x50000000 as region `RTC_SLOW`, with a `NOLOAD` section `.rtc_noinit` in it that `//go:section .rtc_noinit` places a variable in. Neither the image nor the startup code fills it, so a reset keeps its bytes; after power-on they are random.                                                                                                                                                                                                                                                     | committed |
| Panic hook                                     | `src/runtime/panic.go`, `src/runtime/runtime_cortexm_hardfault.go`, `src/runtime/runtime_cortexm_hardfault_debug.go` | `runtime.setPanicHook`, which a program reaches through `//go:linkname`, sets a function the runtime calls once with the message and, where known, the address of a panic that ends the program: before the trap of `-panic=trap`, and before the abort otherwise. A Cortex-M hard fault calls it with the message `hard fault` and the faulting PC before the handler prints, so a USB console that the handler cannot flush loses nothing. The hook may reset the chip. Upstream only prints the panic, so a program learns nothing of it. | committed |
| Defer frame check before unwinding             | `src/runtime/panic.go`, `src/runtime/panic_frame_rp2.go`, `src/runtime/panic_frame_other.go`, `targets/arm.ld`       | `arm.ld` marks the code with `_text_start` and `_text_end`. On the RP2040 and RP2350, `startPanicUnwind` unwinds only to a defer frame whose saved PC lies in the code and whose saved SP lies above the current one, and ends the program with the panic otherwise. Upstream unwinds to every frame, so a frame on an overwritten stack sends the unwind to whatever address the overwrite left.                                                                                                                                            | committed |
| `.coexsleepiram` in the ESP32 linker script    | `targets/esp32.ld`                                                                                                   | Places `.coexsleepiram*` in IRAM next to `.coexiram*`, so espradio can drop the section rename in its `patch-esp32` target.                                                                                                                                                                                                                                                                                                                                                                                                                  | planned   |
| Regulator voltages from eFuse                  | `src/runtime/runtime_esp32s3.go`                                                                                     | Raises the digital and RTC regulators to the chip's eFuse calibration before the CPU clock goes above 80 MHz, as ESP-IDF's `rtc_init.c` and `rtc_clk.c` do. Upstream leaves them at their reset value.                                                                                                                                                                                                                                                                                                                                       | committed |
| Bandgap OCode                                  | `src/runtime/runtime_esp32s3.go`                                                                                     | Sets the bandgap OCode from eFuse, or calibrates it, as ESP-IDF's `rtc_init.c` does. ESP-IDF's `regi2c_ulp.h` does not define the `I2C_ULP_EXT_CODE` and `I2C_ULP_IR_FORCE_CODE` registers that code writes.                                                                                                                                                                                                                                                                                                                                 | planned   |
| Loop registers in the ESP32-S3 interrupt entry | `targets/esp32s3-interrupts.S`                                                                                       | `_handle_level1` saves `LBEG`, `LEND` and `LCOUNT` in its frame, holds `LCOUNT` at 0 while the handler runs, and restores the three before `rfe`, as ESP-IDF's `_xt_context_save` does. Upstream saves none of them, so a handler that runs a loop instruction, as the ROM `memcpy` behind a channel send does, ends an interrupted zero-overhead loop early.                                                                                                                                                                                | committed |
| Loop registers in the ESP32 interrupt entry    | `targets/esp32-interrupts.S`                                                                                         | The same change in the ESP32's `_handle_level1`.                                                                                                                                                                                                                                                                                                                                                                                                                                                                                             | planned   |

A patch that upstream merges drops out at the next rebase. A patch worth
upstream gets a pull request to `tinygo-org/tinygo` once it has run on
hardware; the pull request is public and is the user's decision.

## How a build uses the fork

A build runs the Homebrew compiler binary with `TINYGOROOT` set to this
checkout:

```sh
TINYGOROOT=/Users/ms/git/tinygo GOTOOLCHAIN=local \
  /opt/homebrew/opt/tinygo/libexec/tinygo build -target=esp32s3-generic -o unit.bin ./firmware/unit
```

- `TINYGOROOT` names the tree the compiler reads its runtime, `machine`
  package, device files, linker scripts and target definitions from. The
  compiler accepts a directory as its root when it holds
  `src/runtime/runtime.go` (`goenv/goenv.go`, `sourceDir` and `isSourceDir`),
  and stops with `error: $TINYGOROOT was not set to the correct root`
  otherwise.
- `GOTOOLCHAIN=local` keeps the `go` command TinyGo runs at the installed
  version. TinyGo supports a bounded range of Go releases and refuses one it
  does not know.
- `/opt/homebrew/opt/tinygo` is Homebrew's link to the installed version of
  the formula, so the path stays valid across `brew upgrade tinygo`.
- `tinygo flash`, `tinygo test` and every other subcommand take the root the
  same way.

TinyGo compiles the runtime and the `machine` package from source on every
build, so a patch in this tree takes effect at the next build. Nothing is
installed or rebuilt.

### Why not the `tinygo` command on PATH

`/opt/homebrew/bin/tinygo` is a script that Homebrew writes:

```sh
#!/bin/bash
TINYGOROOT="/opt/homebrew/Cellar/tinygo/0.45.0" exec "/opt/homebrew/Cellar/tinygo/0.45.0/libexec/tinygo"  "$@"
```

It sets `TINYGOROOT` to the Homebrew tree itself and so overrides a
`TINYGOROOT` set by the caller. A build through it uses upstream's runtime
whatever the environment says. Only the binary under `libexec` takes the
root from the environment.

### The compiler and the tree must be the same release

The compiler binary and the runtime source are released together, and a
compiler of one release is not built to compile the runtime of another. The
release of the Homebrew compiler and the tag under `master` must therefore
be the same:

```sh
/opt/homebrew/opt/tinygo/libexec/tinygo version
grep 'const version' /Users/ms/git/tinygo/goenv/version.go
```

The first prints `tinygo version 0.45.0 darwin/arm64 (using go version
go1.27.4 and LLVM version 22.1.4)`, the second `const version = "0.45.0"`.
After `brew upgrade tinygo` the two differ until the stack is rebased onto
the new tag ([Moving to a new upstream release](#moving-to-a-new-upstream-release)).
A Makefile that builds with the fork compares the two before every build,
as [Using the fork from a Makefile](#using-the-fork-from-a-makefile) shows.

### Checking which tree a build used

`tinygo env` prints the root the compiler resolves:

```sh
TINYGOROOT=/Users/ms/git/tinygo /opt/homebrew/opt/tinygo/libexec/tinygo env TINYGOROOT
```

With no patch in the tree, a build through the fork produces the same
firmware as a build through the Homebrew tree:

- The flash images (`-o unit.bin`) of the ESP32 unit firmware are
  identical byte for byte.
- The ELF files differ only in the size of `.strtab`, which holds the
  root's path, and the section-header offset that follows from it. After
  `llvm-objcopy --strip-debug` the Pico 2 W jig firmware's ELF files are
  identical.

A patched tree produces different code, which is how a build shows it read
the fork.

## Using the fork from a Makefile

A Makefile of a library fork, such as espradio or the drivers fork, knows
nothing of this fork. It builds with `TINYGO ?= tinygo`, and the caller sets
the route for one run, as
`make smoke-test TINYGO=/opt/homebrew/opt/tinygo/libexec/tinygo TINYGOROOT=~/git/tinygo`.
Make passes a variable set on its command line into the environment of
every recipe, where the compiler reads `TINYGOROOT`.

A Makefile of an application that builds firmware names the tree and the
compiler in variables a caller can override, and builds through them:

```makefile
TINYGOROOT      ?= $(HOME)/git/tinygo
TINYGO_COMPILER ?= /opt/homebrew/opt/tinygo/libexec/tinygo
TINYGO           = TINYGOROOT=$(TINYGOROOT) GOTOOLCHAIN=local $(TINYGO_COMPILER)
```

`TINYGO` is then used as the command in every recipe, `$(TINYGO) build ...`
and `$(TINYGO) flash ...`. A build that has to use upstream, to compare
against it, runs with `TINYGOROOT=/opt/homebrew/opt/tinygo`.

A build record that keeps an image for later analysis also records the
fork's commit and its uncommitted files, because the runtime the image was
built from is part of what the image is:

```sh
git -C $(TINYGOROOT) rev-parse HEAD
git -C $(TINYGOROOT) status --short -- src targets
```

The reference instance is the viti-styrmis `Makefile` (variables above the
Heltec targets, used by `unit-image`, `heltec`, `heltec-nolora` and
`$(JIG_UF2)`). `grep -l TINYGOROOT ~/git/*/Makefile` finds every Makefile
that builds with the fork.

## What the checkout holds that git does not

| Path                                                        | What                                                              | Made by                                             |
|-------------------------------------------------------------|-------------------------------------------------------------------|-----------------------------------------------------|
| `src/device/esp/*.go`                                       | Register definitions of the ESP32 chips                           | `make gen-device-esp`, ignored by `.gitignore`      |
| `src/device/rp/*.go`                                        | Register definitions of the RP2040 and RP2350                     | `make gen-device-rp`, ignored by `.gitignore`       |
| `lib/clang`                                                 | Link to `/opt/homebrew/opt/tinygo/lib/clang`, Clang's own headers | `ln -sfn`, by hand; never committed                 |
| `build/`                                                    | The device generators `gen-device-svd` and `gen-device-avr`       | the `gen-device-*` targets, ignored by `.gitignore` |
| `lib/picolibc`, `src/net`, `lib/cmsis-svd`, `lib/esp32-svd` | Submodules the ESP and RP builds and the device generation need   | `git submodule update --init`                       |

- A release of TinyGo ships the generated device files and Clang's headers
  inside its root. A source checkout has neither, so a build through a fresh
  checkout fails until they exist.
- `lib/clang` holds headers such as `stdbool.h` that the C parts of a build,
  espradio's included, compile against. It points at Homebrew's tree, whose
  Clang is the one the compiler binary was built with.
- A family whose device files are missing fails the build with `undefined:`
  errors on its register names, such as `undefined: rp.WATCHDOG` for a
  Pico 2 W build without `gen-device-rp`. `make gen-device` generates every
  family; it needs every submodule.
- The other submodules (`lib/nrfx`, `lib/CMSIS`, `lib/avr`, `lib/stm32-svd`,
  `lib/py32-svd`, `lib/wasi-libc`, `lib/musl`, `lib/mingw-w64`,
  `lib/macos-minimal-sdk`, `lib/bdwgc`, `lib/binaryen`) serve chip families
  and hosts no mallorn firmware targets. Fetch the one a new target names
  when its build asks for it.

## Setting up a checkout

On a machine without the checkout:

1. Install the compiler: `brew install tinygo`. Note the release
   `/opt/homebrew/opt/tinygo/libexec/tinygo version` prints.
2. Clone the fork and add upstream:

   ```sh
   git clone https://github.com/mkke/tinygo /Users/ms/git/tinygo
   cd /Users/ms/git/tinygo
   git remote set-url --push origin git@github.com:mkke/tinygo.git
   git remote add upstream https://github.com/tinygo-org/tinygo
   git fetch upstream --tags
   ```

3. Check out `master`. Once the fork's `master` is on GitHub,
   `git checkout master` takes it. Before that, `master` exists only in the
   one checkout ([Publishing](#publishing)).
4. Fetch the submodules the builds need:

   ```sh
   git submodule update --init --depth 1 lib/picolibc src/net lib/cmsis-svd lib/esp32-svd
   ```

5. Generate the device files and link Clang's headers:

   ```sh
   make gen-device-esp gen-device-rp
   ln -sfn /opt/homebrew/opt/tinygo/lib/clang lib/clang
   ```

6. Check the release ([The compiler and the tree must be the same
   release](#the-compiler-and-the-tree-must-be-the-same-release)) and build
   a firmware through the fork
   ([How a build uses the fork](#how-a-build-uses-the-fork)).

The generated files can be compared with the ones Homebrew ships, which
come from the same generator and the same register descriptions:
`cmp src/device/rp/rp2350.go /opt/homebrew/opt/tinygo/src/device/rp/rp2350.go`.

## Adding or changing a patch

- Work on `master` in this checkout. Each patch is one commit, so a rebase
  carries it as a unit and drops it whole when upstream merges it.
- Follow upstream's comment and message style (`AGENTS.md` in this tree):
  short comments with a reference to the datasheet or manual section they
  rest on, no tool attributions.
- A patch reaches a build only through the root: `src/`, `targets/` and
  the generated files. The code under `builder/`, `esp.go` with its
  image header among it, is compiled into the compiler, and the Homebrew
  compiler binary the builds run does not contain it. A change to how an
  image is converted goes into the consuming repository instead
  (viti-styrmis's `esprom`).
- Build every firmware that uses the fork through the patched tree, run
  the changed behaviour on hardware, and record the measurement in the
  consuming repository's documents before the commit.
- Update the patch's row in [The patch stack](#the-patch-stack) in the same
  commit.
- While `master` is not published, a change to a committed patch goes into
  that patch's commit, and the commit's message describes the patch as it
  then stands. No `fixup!` commit is made. `git commit-tree` builds each
  commit of the stack again from its tree, and `git update-ref` moves
  `master`; neither touches the working tree, so uncommitted work in it
  stays. Once `master` is published, a rewrite needs a force push, which
  only the user runs.

## Moving to a new upstream release

The compiler and the tree must move together, in this order:

1. `brew upgrade tinygo`. The compiler now reports the new release, and every
   build through the fork stops at the release check until step 4.
2. Fetch the new tag: `git fetch upstream --tags`.
3. Rebase the stack onto it, naming the old tag as the base:

   ```sh
   git rebase --onto v<new> v<old> master
   ```

   A patch upstream has merged shows up as a conflict or an empty commit and
   is dropped. Update [The patch stack](#the-patch-stack).
4. Bring the submodules to the new tag's commits and regenerate:

   ```sh
   git submodule update --init --depth 1 lib/picolibc src/net lib/cmsis-svd lib/esp32-svd
   make gen-device-esp gen-device-rp
   ```

5. Build every consuming firmware through the fork, and flash and run the
   ones whose runtime path a patch touches.
6. Publish `master`. A rebase rewrites published history, so the push is a
   force push, which only the user runs ([Publishing](#publishing)).

## Publishing

- The fork's `master` goes to `origin`, `github.com/mkke/tinygo`, which is
  public. Every push is the user's decision; an agent lists the outgoing
  commits and asks.
- Fetches use HTTPS, which needs no login. Pushes use SSH through the push
  URL, because this machine holds no HTTPS credential for GitHub: a push
  over HTTPS stops with `could not read Username for 'https://github.com'`.
  A new checkout sets the push URL with
  `git remote set-url --push origin git@github.com:mkke/tinygo.git`. The
  SSH key asks for a touch on every push, so an agent announces the push
  before it runs it. The drivers fork, `~/git/tinygo-drivers`, is set up
  the same way.
- A push after a rebase needs `--force-with-lease`. The agent push tool
  refuses force pushes, so the user runs it.
- `lib/clang` and the generated files are never committed: the first is a
  link into one machine's Homebrew tree, the second is ignored output.

## Failures and what they mean

| Message                                                           | Cause                                                                   | Fix                                                                       |
|-------------------------------------------------------------------|-------------------------------------------------------------------------|---------------------------------------------------------------------------|
| `error: $TINYGOROOT was not set to the correct root`              | `TINYGOROOT` names a directory without `src/runtime/runtime.go`         | Point it at the checkout's top directory                                  |
| `undefined: rp.WATCHDOG` and similar register names               | The device files of that chip family were never generated               | `make gen-device-<family>` in the checkout                                |
| `stdbool.h` or another standard C header not found                | `lib/clang` is missing or points at a removed Homebrew version          | `ln -sfn /opt/homebrew/opt/tinygo/lib/clang lib/clang`                    |
| The release check of a Makefile fails after `brew upgrade tinygo` | The compiler moved to a new release and the stack did not               | [Moving to a new upstream release](#moving-to-a-new-upstream-release)     |
| A build shows no effect of a patch                                | It ran through `/opt/homebrew/bin/tinygo`, which forces Homebrew's root | Build through `/opt/homebrew/opt/tinygo/libexec/tinygo` with `TINYGOROOT` |
| `could not read Username for 'https://github.com'` on a push      | The checkout has no SSH push URL, so the push went over HTTPS           | `git remote set-url --push origin git@github.com:mkke/tinygo.git`         |
