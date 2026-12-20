package main

import (
	"fmt"
	"runtime"

	"github.com/agnosto/fansly-scraper/auth"
	"github.com/agnosto/fansly-scraper/cmd"
	"github.com/agnosto/fansly-scraper/config"
	"github.com/agnosto/fansly-scraper/core"
	"github.com/agnosto/fansly-scraper/download"
	"github.com/agnosto/fansly-scraper/headers"
	"github.com/agnosto/fansly-scraper/logger"
	"github.com/agnosto/fansly-scraper/service"
	"github.com/agnosto/fansly-scraper/ui"
	"github.com/agnosto/fansly-scraper/updater"

	//ksvc "github.com/kardianos/service"

	"context"
	"log"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"syscall"

	//"flag"

	tea "github.com/charmbracelet/bubbletea"
)

var ffmpegAvailable bool

const version = "v0.9.7"

func main() {
	flags, subcommand := cmd.ParseFlags()

	config.VerifyConfigOnStartup()

	configPath := config.GetConfigPath()
	cfg, err := config.LoadConfig(configPath)

	if err != nil && !flags.RunDiagnosis {
		// Only fatal if not running diagnosis, as diagnosis can test a broken config
		p := tea.NewProgram(ui.NewConfigWizardModel())
		if _, perr := p.Run(); perr != nil {
			log.Fatal(perr)
		}
		cfg, err = config.LoadConfig(configPath)
		if err != nil {
			log.Fatal(err)
		}
	}

	// Initialize the logger if config was loaded
	if cfg != nil {
		if err := logger.InitLogger(cfg); err != nil {
			log.Fatal(err)
		}
	}

	if flags.RunDiagnosis {
		diagnosisSuite := cmd.NewDiagnosisSuite(flags.DiagnosisFlags, cfg)
		diagnosisSuite.Run()
		return
	}

	// If --id is provided, use it as the account identifier. It takes
	// precedence over -u/--username when both are set.
	if flags.AccountID != "" {
		if flags.Username != "" && flags.Username != flags.AccountID {
			fmt.Printf("Both --username and --id provided; using --id %s\n", flags.AccountID)
		}
		flags.Username = flags.AccountID
	}

	isCliMode := flags.Username != "" || flags.AccountID != "" || flags.Monitor != "" || subcommand != "" || flags.PostID != ""

	if flags.Version {
		fmt.Printf("Fansly Scraper version %s\n", version)
		return
	}

	switch subcommand {
	case "update":
		if err := updater.CheckForUpdate(version); err != nil {
			fmt.Printf("Error updating: %v\n", err)
			os.Exit(1)
		}
		return
	case "service":
		cmd.RunService()
		return
	case "monitor":
		switch flags.MonitorCommand {
		case "start":
			startMonitoring()
		case "stop":
			stopMonitoring()
		default:
			fmt.Println("Usage: ./fansly-scraper monitor [start|stop]")
		}
		return
	}

	signalChan := make(chan os.Signal, 1)
	signal.Notify(signalChan, os.Interrupt, syscall.SIGTERM)
	go func() {
		<-signalChan
		fmt.Println("Received interrupt signal. Shutting down...")
		//stopMonitoring()
		//cleanupLockFiles()
		os.Exit(0)
	}()

	var updateAvailable bool
	var latestVersion string
	if cfg.Options.CheckUpdates {
		available, latestVer, err := updater.CheckUpdateAvailable(version)
		if err == nil && available {
			updateAvailable = available
			latestVersion = latestVer

			if isCliMode {
				fmt.Printf("Update %s available! Run 'fansly-scraper update' to update.\n", latestVer)
			}
		}
	}

	logger.Logger.Printf("Starting Fansly Scraper version %s", version)

	ffmpegAvailable = cmd.IsFFmpegAvailable()
	logger.Logger.Printf("Ffmpeg Check Returned %v", ffmpegAvailable)

	if flags.Limit > 0 {
		cfg.Options.PostLimit = flags.Limit
		logger.Logger.Printf("Overriding config: Setting Post Limit to %d", flags.Limit)
	}

	downloader, err := download.NewDownloader(cfg, ffmpegAvailable)
	if err != nil {
		logger.Logger.Fatal(err)
	}

	if flags.DumpChatLog && flags.Username != "" {
		// Need to load config and headers manually if not already done in main flow
		cfg, err := config.LoadConfig(config.GetConfigPath())
		if err != nil {
			logger.Logger.Printf("Failed to load config: %v", err)
			os.Exit(1)
		}
		fanslyHeaders, err := headers.NewFanslyHeaders(cfg)
		if err != nil {
			logger.Logger.Printf("Failed to create headers: %v", err)
			os.Exit(1)
		}

		// Perform login to ensure we can fetch user details
		if _, err := auth.Login(fanslyHeaders); err != nil {
			logger.Logger.Printf("Error logging in: %v", err)
			os.Exit(1)
		}

		// Resolve account (accepts username or account ID)
		account, err := core.ResolveAccount(flags.Username, fanslyHeaders)
		if err != nil {
			logger.Logger.Printf("Error resolving account: %v", err)
			os.Exit(1)
		}

		// Run Dump
		if err := downloader.DumpChatLogs(context.Background(), account.ID, account.Username); err != nil {
			logger.Logger.Printf("Error dumping chat logs: %v", err)
			os.Exit(1)
		}
		return
	}

	// Add logic to handle the new --post flag
	if flags.PostID != "" {
		runDownloadPostMode(flags.PostID, downloader)
		return
	}

	if flags.Username != "" && flags.DownloadType == "" {
		if flags.WallID != "" {
			flags.DownloadType = "timeline"
		} else {
			flags.DownloadType = "all"
		}
	}

	if flags.Username != "" && flags.DownloadType != "" {
		// Pass flags.WallID to the function
		runCLIMode(flags.Username, flags.DownloadType, downloader, flags.WallID)
		return
	}

	monitoringService := service.NewMonitoringService(
		filepath.Join(config.GetConfigDir(), "monitoring_state.json"),
		logger.Logger,
	)

	if flags.Monitor != "" {
		cfg, err := config.LoadConfig(config.GetConfigPath())
		if err != nil {
			logger.Logger.Printf("Failed to load config: %v", err)
			os.Exit(1)
		}
		fanslyHeaders, err := headers.NewFanslyHeaders(cfg)
		if err != nil {
			logger.Logger.Printf("Failed to create headers: %v", err)
			os.Exit(1)
		}
		account, err := core.ResolveAccount(flags.Monitor, fanslyHeaders)
		if err != nil {
			logger.Logger.Printf("Error resolving account: %v", err)
			os.Exit(1)
		}
		started := monitoringService.ToggleMonitoring(account.ID, account.Username)
		if started {
			fmt.Printf("Started monitoring for %s\n", account.Username)
		} else {
			fmt.Printf("Stopped monitoring for %s\n", account.Username)
		}
		return
	}

	if subcommand == "monitor" && flags.MonitorCommand == "start" {
		startMonitoring()
		return
	}

	model := ui.NewMainModel(downloader, version, monitoringService, cfg)
	model.UpdateAvailable = updateAvailable
	model.LatestVersion = latestVersion
	p := tea.NewProgram(model, tea.WithAltScreen())

	// Add cleanup on program exit
	defer func() {
		model.Cleanup()
	}()

	if _, err := p.Run(); err != nil {
		logger.Logger.Printf("Error: %v", err)
		os.Exit(1)
	}
}

// New function to handle downloading a single post
func runDownloadPostMode(postIdentifier string, downloader *download.Downloader) {
	fmt.Printf("Starting download for post: %s\n", postIdentifier)
	err := downloader.DownloadPostByID(context.Background(), postIdentifier)
	if err != nil {
		fmt.Printf("Error downloading post: %v\n", err)
		os.Exit(1)
	}
	fmt.Println("Post download complete.")
}

// Updated function signature to accept wallID
func runCLIMode(username string, downloadType string, downloader *download.Downloader, wallID string) {
	cfg, err := config.LoadConfig(config.GetConfigPath())
	if err != nil {
		logger.Logger.Printf("Failed to load config for login: %v", err)
		os.Exit(1)
	}
	fanslyHeaders, err := headers.NewFanslyHeaders(cfg)
	if err != nil {
		logger.Logger.Printf("Failed to create headers for login: %v", err)
		os.Exit(1)
	}

	// Perform the login to populate the user ID
	if _, err := auth.Login(fanslyHeaders); err != nil {
		logger.Logger.Printf("Error logging in: %v", err)
		os.Exit(1)
	}

	// Resolve account - accepts either a username or a Fansly account ID.
	// Numeric IDs are used directly, allowing access to deleted/deactivated
	// accounts that no longer resolve via username lookup.
	account, err := core.ResolveAccount(username, fanslyHeaders)
	if err != nil {
		logger.Logger.Printf("Error resolving account: %v", err)
		os.Exit(1)
	}
	modelID := account.ID
	modelName := account.Username

	var modelObj auth.FollowedModel
	if downloadType == "all" {
		accountDetails, err := auth.GetAccountDetails([]string{modelID}, fanslyHeaders)
		if err != nil {
			logger.Logger.Printf("[WARN] Failed to fetch account details for profile download: %v", err)
		} else if len(accountDetails) > 0 {
			modelObj = accountDetails[0]
		}
	}

	ctx := context.Background()

	switch downloadType {
	case "all":
		// Use wallID parameter
		if err := downloader.DownloadTimeline(ctx, modelID, modelName, wallID); err != nil {
			logger.Logger.Printf("Error downloading timeline: %v", err)
		}
		if err := downloader.DownloadMessages(ctx, modelID, modelName); err != nil {
			logger.Logger.Printf("Error downloading messages: %v", err)
		}
		if err := downloader.DownloadStories(ctx, modelID, modelName); err != nil {
			logger.Logger.Printf("Error downloading stories: %v", err)
		}
		if modelObj.ID != "" {
			if err := downloader.DownloadProfileContent(ctx, modelObj); err != nil {
				logger.Logger.Printf("Error downloading profile content: %v", err)
			}
		}
	case "timeline":
		// Use wallID parameter
		if err := downloader.DownloadTimeline(ctx, modelID, modelName, wallID); err != nil {
			logger.Logger.Printf("Error downloading timeline: %v", err)
		}
	case "messages":
		if err := downloader.DownloadMessages(ctx, modelID, modelName); err != nil {
			logger.Logger.Printf("Error downloading messages: %v", err)
		}
	case "stories":
		if err := downloader.DownloadStories(ctx, modelID, modelName); err != nil {
			logger.Logger.Printf("Error downloading timeline: %v", err)
		}
	default:
		logger.Logger.Printf("Invalid download type. Use 'all', 'timeline', or 'messages'")
		os.Exit(1)
	}
}

func isProcessRunning(pid int) bool {
	if runtime.GOOS == "windows" {
		process, err := os.FindProcess(pid)
		if err != nil {
			return false
		}
		// On Windows, FindProcess always succeeds, so we need to try to get exit code
		processState, err := process.Wait()
		return err == nil && !processState.Exited()
	}
	// Unix-like systems (Linux, macOS)
	process, err := os.FindProcess(pid)
	if err != nil {
		return false
	}
	err = process.Signal(syscall.Signal(0))
	return err == nil
}

func startMonitoring() {
	pidFile := filepath.Join(config.GetConfigDir(), "monitor.pid")

	// Check existing process
	if data, err := os.ReadFile(pidFile); err == nil {
		pid, err := strconv.Atoi(string(data))
		if err == nil && isProcessRunning(pid) {
			fmt.Println("Monitoring process is already running.")
			return
		}
		// Clean up stale PID file
		os.Remove(pidFile)
	}

	pid := os.Getpid()
	pidStr := strconv.Itoa(pid)
	if err := os.WriteFile(pidFile, []byte(pidStr), 0644); err != nil {
		fmt.Printf("Error writing PID file: %v\n", err)
		return
	}

	// Ensure cleanup on exit
	defer func() {
		cleanupLockFiles()
		os.Remove(pidFile)
	}()

	fmt.Printf("Started monitoring process with PID %d\n", pid)

	// Load config and handle potential error
	cfg, err := config.LoadConfig(config.GetConfigPath())
	if err != nil {
		log.Fatal(err)
	}

	// Initialize logger with the loaded config
	if err := logger.InitLogger(cfg); err != nil {
		log.Fatal(err)
	}

	monitoringService := service.NewMonitoringService(
		filepath.Join(config.GetConfigDir(), "monitoring_state.json"),
		logger.Logger,
	)

	monitoringService.StartMonitoring()
	go monitoringService.Run()

	signalChan := make(chan os.Signal, 1)
	signal.Notify(signalChan, os.Interrupt, syscall.SIGTERM)

	<-signalChan
	fmt.Println("Received interrupt signal. Shutting down monitoring...")
	monitoringService.Shutdown()
}

func stopMonitoring() {
	pidFile := filepath.Join(config.GetConfigDir(), "monitor.pid")
	data, err := os.ReadFile(pidFile)
	if err != nil {
		fmt.Println("No monitoring process is running.")
		return
	}

	pid, err := strconv.Atoi(string(data))
	if err != nil {
		fmt.Printf("Error reading PID: %v\n", err)
		return
	}

	process, err := os.FindProcess(pid)
	if err != nil {
		fmt.Printf("Error finding process: %v\n", err)
		return
	}

	if err := process.Signal(os.Interrupt); err != nil {
		fmt.Printf("Error stopping process: %v\n", err)
		return
	}

	if err := os.Remove(pidFile); err != nil {
		fmt.Printf("Error removing PID file: %v\n", err)
		return
	}

	// I don't even think this function would really be used
	// startMonitoring isn't a background process
	cleanupLockFiles()

	fmt.Println("Monitoring process stopped.")
}

func cleanupLockFiles() {
	recordingsPath := filepath.Join(config.GetConfigDir(), "active_recordings")
	files, err := os.ReadDir(recordingsPath)
	if err != nil {
		fmt.Printf("Error reading recordings directory: %v\n", err)
		return
	}

	for _, file := range files {
		if filepath.Ext(file.Name()) == ".lock" {
			lockFile := filepath.Join(recordingsPath, file.Name())
			if err := os.Remove(lockFile); err != nil {
				fmt.Printf("Error removing lock file %s: %v\n", lockFile, err)
			} else {
				fmt.Printf("Removed lock file: %s\n", lockFile)
			}
		}
	}
}
