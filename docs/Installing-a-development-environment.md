# Installing a Go Development Environment

This guide sets up **Git**, **Go**, and a code editor, then has you write and run
your first Go program. By the end you'll have a working Go environment and a
program printing to your terminal. Once done, you can go back to the [instructions for installing goxpyriment](Installation.md)

**What you'll do**

1. Install the tools for your operating system — [macOS](#macos) ·
   [Windows](#windows) · [Linux (Ubuntu)](#linux-ubuntu)
2. [Write and run your first program](#your-first-program-hello-world)
3. (Optional) [Install Claude Code](#optional-install-an-ai-coding-agent),
   an AI coding assistant

---

## macOS

If [Homebrew](https://brew.sh/) is installed, you can install Git and Go with two commands:

```bash
brew install git
brew install go
```

Otherwise, follow the steps below. (Installing Homebrew itself requires an
administrator account. Without one, follow the steps below and use the
no-administrator option for Go.)

### 1. Install Apple Command Line Tools

Before installing anything else, macOS needs its basic developer foundation.

1. Open your **Terminal** (press `Cmd + Space` and type "Terminal").
2. Run:
   ```bash
   xcode-select --install
   ```
3. A popup will appear — click **Install** and agree to the terms.

### 2. Check Git

The Command Line Tools installed in step 1 include Git. Check that it works:

```bash
git --version
```

You don't need a newer Git for goxpyriment. (git-scm.com no longer offers a
standalone macOS installer; if you want a newer version anyway, use
`brew install git`.)

> **No Git?** If the Command Line Tools could not be installed (on a managed
> Mac this may need your IT department), you can still use goxpyriment. Go
> downloads libraries without Git. To get the goxpyriment repository itself, open
> [github.com/chrplr/goxpyriment](https://github.com/chrplr/goxpyriment), click
> **Code → Download ZIP**, and unzip it. You only lose the ability to update it
> with `git pull`.

### 3. Install Go

1. **Download:** Visit [go.dev/dl](https://go.dev/dl/) and select the **macOS** installer (`.pkg`).
   - Apple Silicon (M1/M2/M3/…): choose **ARM64**.
   - Intel Mac: choose **x86-64**.
2. Open the package and follow the wizard.
3. **Verify** (open a **new** Terminal window):
   ```bash
   go version
   ```

> **No administrator rights?** The `.pkg` installer writes to `/usr/local/go`
> and so asks for an administrator password. You can instead install Go in your
> home folder. In Terminal, run:
>
> ```bash
> mkdir -p ~/sdk
> curl -L https://go.dev/dl/go1.26.5.darwin-arm64.tar.gz | tar -C ~/sdk -xz
> echo 'export PATH="$HOME/sdk/go/bin:$PATH"' >> ~/.zprofile
> ```
>
> - On an Intel Mac, replace `darwin-arm64` with `darwin-amd64`. Use the latest
>   version listed on [go.dev/dl](https://go.dev/dl/).
> - Download with `curl` in Terminal, as above, rather than with the browser:
>   files the browser downloads get flagged by Gatekeeper.
> - Do **not** unpack into `~/go`: Go uses that folder for downloaded modules.
> - Open a **new** Terminal window and check with `go version`. To upgrade
>   later, delete `~/sdk/go` and run the first two commands again with the new
>   version.

### 4. Editor: Visual Studio Code (VS Code)

If you do not already have a favourite editor (Vim or Emacs work great too), install VS Code.

1. **Download:** [code.visualstudio.com](https://code.visualstudio.com/).
2. Unzip the download and drag **Visual Studio Code** into your Applications folder.
3. **Add the `code` command to PATH:**
   - Open VS Code, press `Cmd + Shift + P`.
   - Type `shell command` and select **"Shell Command: Install 'code' command in PATH"**.
4. **Install the Go extension:**
   - Click the **Extensions** icon (four squares) in the left sidebar.
   - Search for **"Go"** and install the one by the Go Team at Google.

> ✅ **Tools installed.** Continue to [Your First Program](#your-first-program-hello-world).

---

## Windows

### 1. Install Git

1. **Download:** [git-scm.com/download/win](https://git-scm.com/download/win).
2. Run the `.exe` installer. On most screens you can click **Next**, but note:
   - **Editor:** select "nano" if it not the default (you can change it later).
   - **PATH:** select "Git from the command line and also from 3rd-party software".
   - **Line endings:** choose "Checkout Windows-style, commit Unix-style line endings".
3. **Verify** — open **Command Prompt** (`Win + R`, type `cmd`) and run:
   ```bash
   git --version
   ```

> **No administrator rights?** Use **Portable Git** instead of the installer.
> On the same download page, pick the **Portable ("thumbdrive edition")**
> `.exe` and run it. It just unpacks Git into a folder you choose (for example
> `C:\Users\YourName\AppData\Local\Programs\PortableGit`), with nothing
> installed system-wide.
>
> - Start **Git Bash** by double-clicking `git-bash.exe` in that folder; you
>   can pin it to the taskbar.
> - So that other programs (Command Prompt, your editor) also find `git`, add
>   the folder's `cmd` subfolder (`…\PortableGit\cmd`) to your **user** `Path`,
>   the same way as for Go [below](#2-install-go).

### 2. Install Go

1. **Download:** [go.dev/dl](https://go.dev/dl/) — choose the **Windows** installer (`.msi`).
2. Run the installer; it defaults to `C:\Program Files\Go`.
3. Close any open Command Prompts, then open a new one.
4. **Verify:**
   ```bash
   go version
   ```
   You should see `go version go1.26.5 windows/amd64` or later (goxpyriment needs Go 1.26.5 or newer).

> **No administrator rights?** The `.msi` installer writes to `C:\Program Files`
> and so asks for administrator rights. You can instead install Go in a
> folder you own:
>
> 1. From [go.dev/dl](https://go.dev/dl/), download the **`.zip` archive** for
>    Windows (`windows-amd64.zip`, or `windows-arm64.zip` on an ARM laptop)
>    instead of the `.msi`.
> 2. Extract it into a folder you can write to, for example
>    `C:\Users\YourName\AppData\Local\Programs`. The archive contains a `go`
>    folder, so you end up with `C:\Users\YourName\AppData\Local\Programs\go`.
>    Do **not** extract it to `C:\Users\YourName\go`: Go uses that folder for
>    downloaded modules.
> 3. Add its `bin` subfolder to your **user** `Path`; this needs no
>    administrator rights. Click **Start**, type `environment variables`,
>    choose **"Edit environment variables for your account"**, select **Path**
>    in the upper list, click **Edit → New**, and enter
>    `C:\Users\YourName\AppData\Local\Programs\go\bin`. Click **OK** in both
>    windows.
> 4. Open a **new** terminal and check with `go version`.
>
> To upgrade later, delete the `go` folder and extract the new archive in its
> place.
>
> If your IT department has already installed an older Go (1.21 or later),
> you may not need any of this. When a project requires a newer version, Go
> downloads it automatically, into your own folders, the first time you build
> the project.

### 3. Editor

Any text editor works. If you are new to programming, start with one of the
simpler options below and switch later if you outgrow it.

**Notepad++ (simplest)** — tiny and instant, with Go syntax highlighting. Ideal if
you just want to edit a file (no autocomplete or error checking).

1. **Download:** [notepad-plus-plus.org](https://notepad-plus-plus.org/).
2. Run the installer and accept the defaults.

**Zed (lightweight, with Go support)** — a fast, uncluttered editor that still
gives you autocomplete and inline error checking.

1. **Download:** [zed.dev](https://zed.dev/).
2. Run the installer. The first time you open a `.go` file, Zed offers to install
   the Go tools — accept.

**Visual Studio Code (most popular, more features)** — powerful but can feel
overwhelming at first.

1. **Download:** [code.visualstudio.com](https://code.visualstudio.com/).
2. Run the installer and make sure **"Add to PATH"** is checked.
3. **Set up Go support:**
   - Open VS Code and click the **Extensions** icon (four squares).
   - Search for **"Go"** (by the Go Team at Google) and click **Install**.
   - Press `Ctrl + Shift + P`, type `Go: Install/Update Tools`, select all boxes, and click **OK**.

> ✅ **Tools installed.** Continue to [Your First Program](#your-first-program-hello-world).

---

## Linux (Ubuntu)

### 1. Install Git

Git is available in Ubuntu's package repository:

```bash
sudo apt update
sudo apt install git
```

**Verify:**
```bash
git --version
```

### 2. Install Go

Install the latest version directly from the official site.

1. **Download** the Linux tarball from [go.dev/dl](https://go.dev/dl/):
   ```bash
   wget https://go.dev/dl/go1.26.5.linux-amd64.tar.gz
   ```
   Note: Replace the filename with the latest version shown on the downloads page (and the version for your computer arch (amd vs. arm)).

2. **Extract** to `/usr/local` (this is the standard location):
   ```bash
   sudo rm -rf /usr/local/go
   sudo tar -C /usr/local -xzf go1.26.5.linux-amd64.tar.gz
   ```

3. **Add Go to your PATH.** Append the following lines to `~/.bashrc` (or `~/.zshrc` if you use Zsh):
   ```bash
   export PATH=$PATH:/usr/local/go/bin
   ```
   Then reload your shell:
   ```bash
   source ~/.bashrc
   ```

4. **Verify:**
   ```bash
   go version
   ```

   > **No `sudo` rights?** Install Go in your home folder instead of
   > `/usr/local`. This replaces steps 2 and 3:
   >
   > ```bash
   > mkdir -p ~/sdk
   > tar -C ~/sdk -xzf go1.26.5.linux-amd64.tar.gz
   > echo 'export PATH="$HOME/sdk/go/bin:$PATH"' >> ~/.bashrc
   > source ~/.bashrc
   > ```
   >
   > Do **not** unpack into `~/go`: Go uses that folder for downloaded modules.
   > The `PATH` line puts your Go *before* any older system Go, so your Go is
   > the one that runs. (If an older Go, 1.21 or later, is already installed,
   > it also works: Go downloads a newer version by itself when a project needs
   > one.) Without `sudo` you can't install Git with `apt`, but you rarely need
   > it: see the "No Git?" note in the [macOS section](#2-check-git).

5. **(Optional) Install a few additional tools**

  * If you want a debugger for step by step execution, you can install [delve](https://github.com/go-delve/delve).
  
  
  * To read the documentation locally — both the API reference (via
    [pkgsite](https://github.com/golang/pkgsite)) and this site (via
    [zensical](https://zensical.org/)) — see
    [Viewing the documentation locally](ViewingDocsLocally.md).



   

### 3. Editor: Visual Studio Code (VS Code)

Do this only if you do not already have a favorite code editor. 

1. **Install** via Snap (simplest method):
   ```bash
   sudo snap install --classic code
   ```
   Alternatively, download the `.deb` package from [code.visualstudio.com](https://code.visualstudio.com/) and install with `sudo apt install ./code_*.deb`.

2. **Install the Go extension:**
   - Click the **Extensions** icon (four squares) in the left sidebar.
   - Search for **"Go"** and install the one by the Go Team at Google.
   - Press `Ctrl + Shift + P`, type `Go: Install/Update Tools`, select all, and click **OK**.

> ✅ **Tools installed.** Continue to [Your First Program](#your-first-program-hello-world).

---

## Your First Program (Hello World)

Once Go is installed, let's check that everything works by writing and running a
tiny program. If you have never used a command line before, don't worry — every
step is spelled out below.

### Step 0 — Open a terminal

Almost everything in Go is done from a **terminal** (also called a *command
line*, *command prompt*, or *shell*). This is a window where you type commands
and press **Enter** to run them, instead of clicking buttons. Open it like this:

- **Windows:** the easiest option is the **Git Bash** terminal that was installed
  together with Git. Click the **Start** menu, type `Git Bash`, and press
  **Enter**. (You can also use the built-in **Command Prompt**: press
  `Win + R`, type `cmd`, and press **Enter** — but the commands below assume Git
  Bash.)
- **macOS:** press `Cmd + Space`, type `Terminal`, and press **Enter**.
- **Linux (Ubuntu):** press `Ctrl + Alt + T`, or search for **Terminal** in the
  applications menu.

A new window opens with a blinking cursor, ready for you to type. From here on,
each time you see a command in a grey box, **type it into this terminal and press
Enter**.

> **Tip:** If you want to understand what is going on when you interact with your computer from a terminal, I recommend that you read https://linuxcommand.org/lc3_learning_the_shell.php

### Step 1 — Create a project folder

A Go program lives in its own folder. The commands below create a folder called
`hello`, move into it, and tell Go that this folder is a *module* (a self-
contained project):

```bash
mkdir hello
cd hello
go mod init hello
```

- `mkdir hello` — **m**a**k**e a new **dir**ectory (folder) named `hello`.
- `cd hello` — **c**hange **d**irectory: step inside the folder you just made.
  Every command you type from now on runs *inside* this folder.
- `go mod init hello` — set up the folder as a Go project. (Coming from
  Python? [First Steps in Go](first_steps_in_go.md) explains why Go works with
  folders and a `go.mod` file rather than single scripts.)

> **Where did the folder go?** It is created inside whatever folder the terminal
> is currently "in" — usually your home folder (e.g. `C:\Users\YourName` on
> Windows, or `/home/yourname` on Linux). That is fine for now.

### Step 2 — Create the program file

Now create a text file named `main.go` inside the `hello` folder, using your
editor (VS Code, Zed, Notepad++, …). Open the editor, create a **new file**,
paste the lines below, and save it as `main.go` **inside the `hello` folder**:

```go
package main

import "fmt"

func main() {
    fmt.Println("Hello! Your environment is ready.")
}
```

> **Make sure the file is named exactly `main.go`** (not `main.go.txt`). In
> Notepad++ or VS Code, choose *Save As* and type the full name `main.go`.

### Step 3 — Run the program

Back in the terminal (still inside the `hello` folder), type:

```bash
go run .
```

The `.` means "run the program in the current folder". You should see this line
printed in the terminal:

```
Hello! Your environment is ready.
```

🎉 Congratulations — your Go environment is fully working, and you have just
written and run your first program.

---

## (Optional) Install an AI Coding Agent

An AI Coding agent runs **inside your terminal**. You describe what you want in plain English,
and it reads your files, writes code, runs commands, and explains what it is
doing. It is entirely optional, but many people find it a helpful companion when
learning Go or working with this project.

There exists several AI coding agents. Here I describe [Claude Code](https://claude.com/claude-code). 
Instructions for installation are available at https://code.claude.com/docs/en/quickstart

> **You will need an account.** Claude Code requires either a Claude
> subscription (Pro or Max) or an Anthropic API account with billing set up. The
> first time you run it, it walks you through signing in.

### First run

> You may need to **close and reopen your terminal** after installing so that the
> `claude` command becomes available.

1. In your terminal, move into a project folder (for example the `hello` folder
   you created above, or your copy of this repository):
   ```bash
   cd hello
   ```
2. Start Claude Code:
   ```bash
   claude
   ```
3. The first time, it asks you to log in — follow the on-screen instructions to
   sign in with your Claude or Anthropic account.
4. Once you see the prompt, just type a request in plain English and press
   **Enter**, for example:
   ```
   Explain what the main.go file does, line by line.
   ```

To leave Claude Code, type `/exit` (or press `Ctrl + C` twice).

> **Verify the install** at any time with:
> ```bash
> claude --version
> ```
