//go:build !js

// Command own-code opens the Code Review app.
// Pass -web to serve the interactive picture in a browser instead.
package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"os"

	"github.com/chinmay-sawant/own-code/internal/app"
	"github.com/chinmay-sawant/own-code/internal/benchdump"
	"github.com/chinmay-sawant/own-code/internal/remote"
	"github.com/chinmay-sawant/own-code/internal/wsl"
	"github.com/chinmay-sawant/ownframe"
)

func main() {
	webMode := flag.Bool("web", false, "serve the picture in a browser on -addr")
	detach := flag.Bool("d", false, "run detached from this terminal and return immediately")
	flag.BoolVar(detach, "detach", false, "same as -d")
	addr := flag.String("addr", "127.0.0.1:8145", "listen address for -web")
	root := flag.String("root", ".", "directory to browse; when omitted the last opened project reopens")
	files := flag.Int("files", app.MaxWorkspaceFiles, "explicit N runs a full scan up to N files; default is lazy (ReadDir root only, folders load on expand)")
	dev := flag.Bool("dev", false, "open the developer tools dock at startup")
	perf := flag.Bool("perf", true, "enable pipeline sampling for the devtools Frame tab")
	bench := flag.Bool("bench", false, "record pprof profiles, frame samples and every changed display list into the Windows Downloads folder (Windows only; needs a build with -tags ownframe_debug)")
	benchCPU := flag.Bool("bench-cpu", true, "with -bench: also record pprof CPU profiles (-bench-cpu=false records only heap profiles, display lists and frame samples)")
	windowControl := flag.Bool("window-control", true, "draw custom minimize, maximize, and close controls in the titlebar")
	fps := flag.Int("fps", 0, "desktop present cap: 60/120/144/240, -1/0 uncapped (default); Updates run at cap+20, idle still parks")
	wslHost := flag.Bool("wsl-host", false, "run as a headless workspace host on stdio; started by the Windows UI through wsl.exe")
	wsl.AddWSLFlags(flag.CommandLine)
	flag.Parse()
	if *wslHost {
		// Stdout carries the binary protocol; anything else printed there
		// would corrupt it, so logs go to stderr.
		log.SetOutput(os.Stderr)
		if err := remote.Serve(os.Stdin, os.Stdout); err != nil {
			log.Fatalf("own-code: wsl host: %v", err)
		}
		return
	}
	defer remote.CloseAll()
	if *detach && os.Getenv(detachEnv) == "" {
		logPath, err := detachLogPath()
		if err != nil {
			log.Fatalf("own-code: cannot prepare detach log: %v", err)
		}
		rotateDetachLog(logPath)
		pid, err := startDetached(logPath)
		if err != nil {
			log.Fatalf("own-code: detach failed: %v", err)
		}
		fmt.Printf("own-code: running detached (pid %d), logs at %s\n", pid, logPath)
		return
	}

	rootExplicit := false
	flag.Visit(func(f *flag.Flag) {
		if f.Name == "root" {
			rootExplicit = true
		}
	})

	a, err := app.NewWithLimit(app.ResolveStartupRoot(rootExplicit, *root), *files)
	if err != nil {
		log.Fatal(err)
	}
	defer a.Close()

	a.EnableSession()
	a.AutoConnectOpenCode()

	fpsSet := false
	flag.Visit(func(f *flag.Flag) {
		if f.Name == "fps" {
			fpsSet = true
		}
	})
	a.SetFPSCLI(*fps, fpsSet)

	devSet := false
	flag.Visit(func(f *flag.Flag) {
		if f.Name == "dev" {
			devSet = true
		}
	})

	ctx := context.Background()
	a.ReloadChanges(ctx, false)
	a.OpenChatPanelOnStart(ctx)
	// The dock stays hidden by default. A restored session that remembers an
	// open dock must not reopen it unless the launch passed -dev=true;
	// F12/Ctrl+Shift+I and SetDevTools still toggle it at runtime.
	if devSet {
		a.SetDevTools(*dev)
	} else {
		a.SetDevTools(false)
	}

	if *bench {
		*perf = true // the recorder reads the frame stats and debug listener
	}
	if *perf {
		a.Page().Window().SetPerf(true)
	}

	if *webMode {
		if err := ownframe.ServeWithOptions(ctx, a.Page(), *addr, ownframe.ServeOptions{InsecureAllowPprof: *perf}); err != nil {
			log.Fatal(err)
		}

		return
	}

	// Custom window controls are desktop window only. The web preview keeps the
	// native frame and hides the in-page controls.
	a.SetWindowControl(*windowControl)

	if err := a.StartWatcher(ctx); err != nil {
		if appErr := app.AppErrorAt(err); appErr != nil {
			log.Printf("own-code: watcher degraded (%s): %v", appErr.UserMessage(), err)
		} else {
			log.Printf("own-code: watcher unavailable: %v", err)
		}
	}
	stopBenchFn := func() {}
	options := ownframe.WindowOptions{
		CustomHeader: a.WindowControl(),
		PlacementID:  "own-code",
		MaxFPS:       a.WindowMaxFPSValue(),
		Perf:         *perf,
	}
	if *dev && *perf || *bench {
		options.DebugAddr = *addr
	}
	if *bench {
		dir, err := benchdump.DefaultDir()
		if err != nil {
			log.Fatal(err)
		}
		stopBench, err := benchdump.Start(ctx, benchdump.Config{Dir: dir, BaseURL: "http://" + *addr, NoCPU: !*benchCPU})
		if err != nil {
			log.Fatal(err)
		}
		stopBenchFn = stopBench
	}
	if a.WindowControl() {
		options.Draggable = a.WindowControlDrag
	}
	runErr := ownframe.RunWithOptions(ctx, a.Page(), options)
	a.StopWatcher()
	stopBenchFn() // log.Fatal below skips defers; finish the profile first

	if runErr != nil {
		log.Fatal(runErr)
	}
}
