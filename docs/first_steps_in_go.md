---
title: First Steps in Go (for Python users)
author: Christophe Pallier <christophe@pallier.org>
date: 2026-12-13
---

# First Steps in Go (for Python users)

Most people who use goxpyriment meet Go for the first time through it. If you
come from Python (Expyriment, PsychoPy, …), you already know how to program. What
is new is the **toolchain**: how a program is laid out on disk, how it is run,
and how its dependencies are managed. This page explains those ideas and the few
language habits that trip up Python users most often.

It explains the concepts. For a step-by-step walkthrough, from an empty folder to
a program you can share, see [Creating Your Own Experiment](CreatingYourOwnExperiment.md).
If Go is not installed yet, start with
[Installing a Go development environment](Installing-a-development-environment.md).

---

## 1. The big picture: Python vs Go

| | Python | Go |
|---|---|---|
| Unit of code | a script, `experiment.py` | a **folder** (a *package*) holding one or more `.go` files |
| Run it | `python experiment.py` | `go run .` (compiles, then runs) |
| Execution | interpreted at run time | compiled to machine code beforehand |
| Dependencies declared in | `requirements.txt` / `pyproject.toml` | `go.mod` |
| Exact versions locked in | a lock file, if you use one | `go.sum` (always) |
| Install a dependency | `pip install pkg` | `go mod tidy` (or `go get pkg`) |
| Isolation between projects | a virtualenv / conda env to create and activate | nothing to do: each project's `go.mod` decides its versions |
| Share with a colleague | the `.py` plus "install Python 3.x and these packages" | **one executable file**, with no Python, Go or SDL needed on their machine |
| Typing | dynamic; errors show up at run time | static; most errors show up **at compile time** |

The last two rows are the main reasons goxpyriment uses Go. A compiled program
cannot fail on the participant's machine because a package is missing. And many
mistakes that Python would report halfway through a session (a typo in a
variable name, a string passed where a number was expected) stop the build
before the experiment ever starts.

---

## 2. One folder = one program

In Python the unit is the file. In Go it is the **folder**. Every `.go` file in a
folder belongs to the same *package*, and a package named `main` that contains a
function `func main()` is a program.

So a program can be split across several files with **no imports between them**:

```text
my_experiment/
├── go.mod
├── go.sum
├── main.go        // package main — func main() lives here
├── trials.go      // package main — buildTrials(), loadCSV(), …
└── stimuli.go     // package main — makeFixation(), …
```

`main.go` can call `buildTrials()` from `trials.go` directly. All files in the
folder see each other's functions, types and variables, as if they were one big
file. The file names do not matter to Go; choose them to help *you* find things.

Two consequences:

- **One program per folder.** Two files that each define `func main()` in the
  same folder do not compile. To make a second experiment, make a second folder.
- **Everything in the folder is compiled together.** Don't leave an old
  `main_backup.go` lying around with a copy of your functions: Go will complain
  that they are declared twice. Rename it to `main_backup.go.txt` or move it out.

---

## 3. `go run .` and `go build .`

From inside the program's folder:

```bash
go run .      # compile the program in this folder and run it right away
go build .    # compile it into an executable file, and stop there
```

The `.` means "the package in the current folder". Always pass the **folder**,
never a file name:

```bash
go run main.go    # WRONG: compiles ONLY main.go, ignoring trials.go and stimuli.go
```

With a program split over two files, this fails with a message that looks
unrelated to the cause:

```text
# command-line-arguments
./main.go:5:27: undefined: greeting
```

`greeting` is defined in another file of the folder, which `go run main.go` did
not include. With `go run .` the same program runs.

Other things worth knowing:

- **Arguments after `.` go to your program**, not to Go:
  `go run . -w -s 7` runs the experiment in a window for subject 7.
- `go build .` names the executable after the module (by default, the folder):
  `my_experiment` on macOS/Linux, `my_experiment.exe` on Windows. Use `-o` to
  choose: `go build -o builds/stroop .`
- **The first build is slow, the next ones are fast.** The first time, Go
  downloads the dependencies and compiles them. Everything is cached (in your
  home folder), so later builds only recompile what changed.
- `go run .` builds into a temporary folder and leaves nothing behind. During
  development, `go run .` is all you need; run `go build .` when you want a file
  to hand to someone.
- You can run a program in **another** folder without `cd`-ing into it:
  `go run ./examples/Stroop_task -w` (note the `./`, which marks a path, not a
  package name).

---

## 4. `go.mod` and `go.sum`: your project's dependencies

A folder with a `go.mod` file is a **module**: a project with its own list of
dependencies. You create it once:

```bash
go mod init my_experiment   # creates go.mod
go mod tidy                 # fills it in from your import lines
```

Without a `go.mod`, Go refuses to build:

```text
go: go.mod file not found in current directory or any parent directory; see 'go help modules'
```

The name you give `go mod init` is arbitrary for a program like an experiment.
Any short word works. (It only matters for a *library* that other people
import, where it is the import path, like `github.com/chrplr/goxpyriment`.)

### What `go.mod` contains

After `go mod tidy`, a goxpyriment experiment's `go.mod` looks like this:

```text
module my_experiment

go 1.26.5

require github.com/chrplr/goxpyriment v0.38.1

require (
	github.com/Zyko0/go-sdl3 v0.1.1 // indirect
	github.com/ebitengine/purego v0.10.2 // indirect
	...
)
```

- `module`: the name given to `go mod init`.
- `go 1.26.5`: the minimum Go version needed to build. If your installed Go is
  older, Go **downloads the right version by itself** the first time it needs it,
  and prints a line like
  `go: github.com/chrplr/goxpyriment@v0.38.1 requires go >= 1.26.5; switching to go1.26.x`.
  You don't have to reinstall Go for that.
- The first `require` lists what your code imports directly, with an **exact
  version**.
- The `// indirect` entries are the dependencies of your dependencies. Go
  manages them; leave them alone.

`go.sum` holds a checksum for every one of those modules, so that the code
downloaded on a colleague's machine is byte-for-byte the code you tested. You
never edit it by hand.

**Keep both files with your code** (commit them to git, put them in the zip you
send). With them, anyone running `go build .` gets exactly the same versions as
you did, even years later. They play the role of a pinned `requirements.txt` and
a lock file, with nothing to activate.

### The one command to remember: `go mod tidy`

Run `go mod tidy` whenever you **add or remove an `import`**. It downloads what
is missing, drops what is no longer used, and updates `go.mod`/`go.sum`. If you
forget, the build tells you:

```text
main.go:4:2: no required module provides package github.com/chrplr/goxpyriment/control; to add it:
	go get github.com/chrplr/goxpyriment/control
```

`go mod tidy` is the simplest answer to that message.

Packages from Go's **standard library** (`fmt`, `strings`, `math/rand`,
`encoding/csv`, …) need no download and never appear in `go.mod`.

### Changing the goxpyriment version

`go mod tidy` picks the latest release the first time and then **keeps that
version**. Nothing upgrades behind your back, even when a new goxpyriment comes
out: an experiment that ran correctly keeps building the same way. To upgrade
deliberately:

```bash
go get github.com/chrplr/goxpyriment@latest    # the newest release
go get github.com/chrplr/goxpyriment@v0.38.1   # or a specific one
go mod tidy
```

The releases are listed on the
[GitHub releases page](https://github.com/chrplr/goxpyriment/releases).

### Where the downloads go (and why there are no virtualenvs)

Downloaded modules are stored once, in a shared cache (`go env GOMODCACHE`
prints where, usually `~/go/pkg/mod`). Every version lives in its own
read-only directory, so two projects that need different goxpyriment versions
simply point at different directories. That is why Go has no equivalent of a
virtualenv: there is nothing to create, activate or deactivate.

---

## 5. Where to put your experiment

There are two good places, and one trap in between.

**A. Inside your clone of goxpyriment, under `examples/`.** If you cloned the
repository (see [Installation](Installation.md)), you can create
`goxpyriment/examples/my_experiment/` with just your `.go` files and **no
`go.mod`**. It uses the shared `examples/go.mod`, which points at the library
in the clone itself. So you always build against your local copy, including
whatever `git pull` brought in. This is also where an AI coding agent puts a new
experiment when you ask it to "add an example". Run it from the repository root:

```bash
go run ./examples/my_experiment -w
```

**B. In a folder of your own, outside the clone.** Anywhere else on disk (e.g.
`~/experiments/my_experiment/`), create the module with `go mod init` +
`go mod tidy` as in section 4. It then uses the *published* goxpyriment version
recorded in its `go.mod`. This is the right choice for an experiment you will
keep, version and share on its own.

**The trap: a folder with its own `go.mod` inside the clone.** The repository
has a `go.work` file at its root that tells Go which modules belong to the
workspace. A new module created elsewhere inside the clone is not one of them,
and building it fails with a confusing message:

```text
main module (github.com/chrplr/goxpyriment) does not contain package github.com/chrplr/goxpyriment/my_experiment
```

Fix it in one of these ways:

- move the folder **out** of the clone (option B); or
- delete its `go.mod`/`go.sum` and put it under `examples/` (option A); or
- build it with the workspace switched off: `GOWORK=off go run .`

> **Browser builds.** goxpyriment's own `go.mod` contains a `replace` line
> that swaps the SDL binding for a fork able to run in a web browser. `replace`
> lines apply only to the module that contains them; they are **not** passed
> on to projects that use goxpyriment. A standalone module (option B) builds
> fine for the desktop. To build it for the browser, copy that `replace` line
> into your own `go.mod`; see
> [Publishing an example as a standalone repository](StandaloneExampleRepo.md)
> and [WASM](WASM.md).

---

## 6. Tools you get for free

The `go` command comes with everything a project needs; there is nothing more to
install.

| Command | What it does | Python equivalent |
|---|---|---|
| `go fmt ./...` | Reformats your code in the one official style | `black` |
| `go vet ./...` | Reports suspicious code that compiles but is probably wrong | `pylint` / `ruff` (partly) |
| `go doc control.Experiment` | Shows the documentation of a function or type in the terminal | `help(...)` / `pydoc` |
| `go test ./...` | Runs the `_test.go` files | `pytest` |
| `go build` with `GOOS`/`GOARCH` | Builds for another OS (see [Creating Your Own Experiment](CreatingYourOwnExperiment.md#step-8-build-for-other-operating-systems-to-share-with-colleagues)) | — |

`./...` means "this folder and everything below it".

With the Go extension installed, your editor (VS Code, Zed, …) runs these
checks as you type: errors are underlined before you even run the program, and
the file is reformatted on save. To browse the goxpyriment API in a web browser,
see [Viewing the documentation locally](ViewingDocsLocally.md).

---

## 7. Language habits that trip up Python users

This is not a Go course. The [Tour of Go](https://go.dev/tour) is an excellent
interactive one that takes an afternoon. These are the differences that most
often surprise people coming from Python.

**Variables are declared, and have a fixed type.** `:=` declares a new variable
(its type is inferred), and `=` assigns to an existing one.

```go
n := 10        // new variable, type int
n = 20         // assignment: fine
n = "twenty"   // compile error: n is an int
var rt float64 // declared without a value: starts at 0 (never "None")
```

**Unused variables and unused imports are errors**, not warnings:

```text
./main.go:5:2: "os" imported and not used
./main.go:9:2: declared and not used: x
```

While experimenting, assign the variable to `_` (`_ = x`) to silence it. A
good editor removes unused imports automatically on save.

**Strings use double quotes.** `"hello"` is a string; `'h'` is a single
character (a *rune*), and `'hello'` does not compile. Backquotes give raw,
multi-line strings: `` `C:\data\stimuli` ``.

**Lists and dicts are slices and maps.**

```go
words := []string{"red", "green", "blue"}   // slice, like a list
words = append(words, "yellow")             // append returns the new slice: re-assign it
fmt.Println(len(words), words[0], words[1:3])

rt := map[string]float64{"congruent": 512.3}  // map, like a dict
rt["incongruent"] = 601.8
v, ok := rt["neutral"]   // missing key: v is 0 and ok is false (no KeyError)
```

A slice holds a single type: no mixing ints and strings as in a Python list. To
group values of different types, define a `struct` (much like a `@dataclass`):

```go
type Trial struct {
	Word      string
	Color     string
	Congruent bool
}
trials := []Trial{{"RED", "red", true}, {"RED", "green", false}}
```

**`for` is the only loop.**

```go
for i := 0; i < 10; i++ { … }          // C-style counter
for i, w := range words { … }          // like enumerate(words)
for _, w := range words { … }          // like `for w in words`
for key, value := range rt { … }       // like rt.items() — the order is random
for { … }                              // like `while True`
```

**Errors are return values, not exceptions.** A function that can fail returns
an `error` as its last result, and the caller checks it right away:

```go
data, err := os.ReadFile("trials.csv")
if err != nil {
	log.Fatalf("cannot read trials: %v", err)
}
```

There is no `try`/`except`. That is verbose, but it puts every failure point in
plain sight. Look at the examples to see how goxpyriment code checks its errors.

**Capitalized names are public.** `stimuli.NewTextLine` is usable from your code
because it starts with a capital letter; a lower-case `newTextLine` would be
private to its package. That is the whole rule: no `public`/`private` keywords
and no leading underscores.

**Numbers do not mix silently.**

| Expression | Python 3 | Go |
|---|---|---|
| `7 / 2` | `3.5` | `3` (integer division, like `//`) |
| `7.0 / 2` | `3.5` | `3.5` |
| `n / 2.5` with `n` an int variable | works | compile error: convert first, `float64(n) / 2.5` |
| `-7 % 3` | `2` | `-1` (the sign follows the dividend) |

**No default or keyword arguments.** Every argument is passed, in order. Long
argument lists are usually replaced by a struct of options, or by several
functions (`NewTextLine`, `NewTextBox`, …).

**Braces, not indentation, delimit blocks**, and the opening `{` must be on the
same line as the `if`/`for`/`func`. Indentation is then fixed by `go fmt`, so
you never argue about it.

**`defer` runs a call when the function returns.** `defer exp.End()` right after
creating the experiment guarantees the screen is closed and the data file
flushed, however `main` exits. It plays the role of Python's `with` blocks and
`finally:` clauses.

---

## 8. Error messages you will meet, and what to do

| Message | Cause | Fix |
|---|---|---|
| `go.mod file not found in current directory or any parent directory` | No module here | `go mod init my_experiment && go mod tidy`, or `cd` into the right folder |
| `no required module provides package …` | An import is not in `go.mod` yet | `go mod tidy` |
| `undefined: someFunction` | Used `go run main.go`, which left out the file that defines it; or a typo | `go run .`; check the spelling (Go is case-sensitive) |
| `"os" imported and not used` / `declared and not used: x` | Leftover import or variable | Remove it (or `_ = x` while testing) |
| `main redeclared in this block` / `… redeclared` | Two files in the folder define the same name, e.g. two `func main()` | One program per folder; move or rename the other file |
| `main module (github.com/chrplr/goxpyriment) does not contain package …` | A module with its own `go.mod` inside the goxpyriment clone | See [section 5](#5-where-to-put-your-experiment) |
| `cannot use x (variable of type int) as float64 value` or `2.5 (untyped float constant) truncated to int` | Mixed number types | Convert explicitly: `float64(x)` |
| `more than one character in rune literal` | A string in single quotes, `'hello'` | Use double quotes: `"hello"` |

---

## Where to go next

- [Creating Your Own Experiment](CreatingYourOwnExperiment.md): from an empty
  folder to an executable you can share, step by step.
- [Getting Started](GettingStarted.md): worked tutorials covering trials, data
  logging, RSVP and reaction times.
- [Gallery of Examples](GalleryOfExamples.md): complete experiments to copy and
  adapt.
- [A Tour of Go](https://go.dev/tour) and [Effective Go](https://go.dev/doc/effective_go)
  to learn the language itself.
