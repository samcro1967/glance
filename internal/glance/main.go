package glance

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"golang.org/x/crypto/bcrypt"
)

var buildVersion = "dev"
var buildRevision = ""
var docsREADME []byte
var docsContributing []byte

func MainWithRootDocs(readme, contributing []byte) int {
	docsREADME = readme
	docsContributing = contributing
	return Main()
}

func Main() int {
	options, err := parseCliOptions()
	if err != nil {
		fmt.Println(err)
		return 1
	}

	switch options.intent {
	case cliIntentVersionPrint:
		fmt.Println(buildVersion)
	case cliIntentServe:
		if err := serveApp(options.configPath); err != nil {
			fmt.Println(err)
			return 1
		}
	case cliIntentConfigValidate:
		parsed, err := parseYAMLIncludesWithSources(options.configPath)
		if err != nil {
			fmt.Printf("Could not parse config file: %v\n", err)
			return 1
		}

		validatedConfig, err := newConfigFromParsedYAML(parsed)
		if err != nil {
			printConfigValidationError(err)
			return 1
		}
		logConfigPropertyDiagnostics(validatedConfig.propertyDiagnostics)
		if issues := configValidationIssues(validatedConfig); len(issues) > 0 {
			printRecoverableConfigValidationErrors(issues)
			return 1
		}
	case cliIntentConfigPrint:
		parsed, err := parseYAMLIncludesWithSources(options.configPath)
		if err != nil {
			fmt.Printf("Could not parse config file: %v\n", err)
			return 1
		}

		fmt.Println(string(parsed.Contents))
	case cliIntentSensorsPrint:
		return cliSensorsPrint()
	case cliIntentMountpointInfo:
		return cliMountpointInfo(options.args[1])
	case cliIntentReleaseNotesPreview:
		var err error
		if len(options.args) == 2 {
			err = printReleaseNotesDraft(options.args[1], os.Stdout)
		} else {
			err = printReleaseNotesPreview(os.Stdin, os.Stdout)
		}
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 1
		}
	case cliIntentDiagnose:
		runDiagnostic()
	case cliIntentSecretMake:
		key, err := makeAuthSecretKey(AUTH_SECRET_KEY_LENGTH)
		if err != nil {
			fmt.Printf("Failed to make secret key: %v\n", err)
			return 1
		}

		fmt.Println(key)
	case cliIntentPasswordHash:
		password := options.args[1]

		if password == "" {
			fmt.Println("Password cannot be empty")
			return 1
		}

		if len(password) < 6 {
			fmt.Println("Password must be at least 6 characters long")
			return 1
		}

		hashedPassword, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
		if err != nil {
			fmt.Printf("Failed to hash password: %v\n", err)
			return 1
		}

		fmt.Println(string(hashedPassword))
	}

	return 0
}

func printRecoverableConfigValidationErrors(issues []error) {
	fmt.Println("Configuration contains recoverable errors:")
	for _, issue := range issues {
		var diagnostic *configDiagnostic
		if errors.As(issue, &diagnostic) {
			location := diagnostic.File
			if diagnostic.Line > 0 {
				location = fmt.Sprintf("%s:%d", location, diagnostic.Line)
			}
			if location != "" {
				fmt.Printf("  - %s: %s\n", location, diagnostic.Message)
				continue
			}
		}
		fmt.Printf("  - %v\n", issue)
	}
}

func logRecoverableConfigErrors(issues []error) {
	for _, issue := range issues {
		logConfigDiagnostic(
			slog.LevelWarn,
			"Recoverable configuration error; continuing with degraded configuration",
			issue,
		)
	}
}

func printConfigValidationError(err error) {
	var diagnostic *configDiagnostic
	if errors.As(err, &diagnostic) {
		fmt.Println("Configuration is invalid:")
		if diagnostic.File != "" {
			fmt.Printf("  file: %s\n", diagnostic.File)
		}
		if diagnostic.Line > 0 {
			fmt.Printf("  line: %d\n", diagnostic.Line)
		}
		fmt.Printf("  error: %s\n", diagnostic.Message)
		return
	}

	fmt.Printf("Config file is invalid: %v\n", err)
}

func logConfigDiagnostic(level slog.Level, message string, err error) {
	var diagnostic *configDiagnostic
	attrs := make([]any, 0, 6)

	if errors.As(err, &diagnostic) {
		if diagnostic.File != "" {
			attrs = append(attrs, "file", diagnostic.File)
		}
		if diagnostic.Line > 0 {
			attrs = append(attrs, "line", diagnostic.Line)
		}
		attrs = append(attrs, "error", diagnostic.Message)
	} else {
		attrs = append(attrs, "error", err)
	}

	switch {
	case level >= slog.LevelError:
		slog.Error(message, attrs...)
	case level >= slog.LevelWarn:
		slog.Warn(message, attrs...)
	case level >= slog.LevelInfo:
		slog.Info(message, attrs...)
	default:
		slog.Debug(message, attrs...)
	}
}

func serveApp(configPath string) error {
	slog.Info(
		"Application starting",
		"version", buildVersion,
		"revision", shortBuildRevision(buildRevision),
		"repository", "https://github.com/samcro1967/glance",
		"config", configPath,
	)

	startupCtx, stopStartupSignals := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	parsedConfig, initialConfig, err := loadStartupConfig(startupCtx, configPath)
	stopStartupSignals()
	if errors.Is(err, context.Canceled) {
		return nil
	}
	if err != nil {
		return err
	}
	logRecoverableConfigErrors(initialConfig.recoverableErrors)
	logConfigPropertyDiagnostics(initialConfig.propertyDiagnostics)

	initialApp, err := newApplication(initialConfig)
	if err != nil {
		return fmt.Errorf("creating application: %w", err)
	}

	configDiagnostics := newConfigRuntimeDiagnostics(configPath)
	profilingDiagnostics := newProfilingRuntimeDiagnostics()
	initialApp.configDiagnostics = configDiagnostics
	initialApp.profilingDiagnostics = profilingDiagnostics
	initialApp.acceptInspectorSource(parsedConfig, nil)
	generation := &runtimeGeneration{config: &initialApp.Config}
	editor := newConfigEditor(configPath, generation)
	initialApp.configEditor = editor

	initialHandler := initialApp.router()
	server, err := newProcessServer(
		initialApp.Config.Server.Host,
		initialApp.Config.Server.Port,
		initialHandler,
	)
	if err != nil {
		return fmt.Errorf("starting server: %w", err)
	}
	server.profileDiagnostics = profilingDiagnostics
	server.setActiveApplication(initialApp)
	editor.server = server

	generation.runtime = initialApp.startRuntime()

	server.reconcileProfiling(initialApp.Config.Server.FrontendDiagnostics)
	configDiagnostics.recordLoaded(time.Now())

	var absAssetsPath string
	if initialApp.Config.Server.AssetsPath != "" {
		absAssetsPath, _ = filepath.Abs(initialApp.Config.Server.AssetsPath)
	}

	slog.Info(
		"Server starting",
		"host", initialApp.Config.Server.Host,
		"port", initialApp.Config.Server.Port,
		"base_url", initialApp.Config.Server.BaseURL,
		"assets_path", absAssetsPath,
	)
	slog.Info("Application configuration loaded successfully")
	if initialApp.Config.Server.ConfigInspector.Editor.httpEditingEnabled() {
		warnConfigEditorHTTP()
	}

	exitChannel := make(chan error, 1)
	go func() {
		if err := server.serve(); err != nil {
			slog.Error("Server stopped unexpectedly", "error", err)
			reportExitError(exitChannel, fmt.Errorf("serving application: %w", err))
			return
		}
		reportExitError(exitChannel, nil)
	}()

	var reloadGuard configEditorReloadGuard // Used only inside the generation coordinator.
	onChange := func(newParsed *parsedYAMLConfig) error {
		active := generation.runtime.app
		if newParsed.inspectorSourceOnly {
			if !reloadGuard.current() {
				return errConfigEditConflict
			}
			state := active.configInspector.Load()
			// The watcher now compares equivalence to the accepted YAML,
			// including after a rejection. For variable-driven sources,
			// also verify the expanded image before clearing that rejection.
			if state != nil && state.candidateRejected && bytes.Contains(newParsed.Contents, []byte("${")) {
				_, verified, err := compileRuntimeConfig(configPath, newParsed)
				if err != nil || verified.editSemanticDigest != active.Config.editSemanticDigest {
					active.rejectInspectorSource(newParsed)
					return errConfigEditValidation
				}
			}
			active.acceptInspectorSource(newParsed, state)
			return nil
		}

		configDiagnostics.recordReloadAttempt(time.Now())
		slog.Info("Configuration changed, reloading")

		newParsed, candidateConfig, err := compileRuntimeConfig(configPath, newParsed)
		if err != nil {
			configDiagnostics.recordReloadRejected(err)
			active.rejectInspectorSource(newParsed)
			logConfigDiagnostic(
				slog.LevelWarn,
				"Configuration reload rejected; keeping existing application",
				err,
			)
			return err
		}
		if err := reloadGuard.check(candidateConfig, newParsed); err != nil {
			if !errors.Is(err, errConfigEditConflict) {
				configDiagnostics.recordReloadRejected(err)
				active.rejectInspectorSource(newParsed)
				slog.Warn("Configuration reload could not verify the candidate recovery lock", "error", err)
			}
			return err
		}
		logRecoverableConfigErrors(candidateConfig.recoverableErrors)
		logConfigPropertyDiagnostics(candidateConfig.propertyDiagnostics)

		prepared, err := generation.prepare(candidateConfig, configDiagnostics, profilingDiagnostics, false)
		var previousRuntime *applicationRuntime
		if err == nil {
			defer prepared.discard()
			prepared.runtime.app.acceptInspectorSource(newParsed, active.configInspector.Load())
			if !reloadGuard.current() {
				return errConfigEditConflict
			}
			previousRuntime, err = generation.publish(server, prepared)
		}
		if err != nil {
			configDiagnostics.recordReloadRejected(err)
			active.rejectInspectorSource(newParsed)
			slog.Warn(
				"Application reload rejected; keeping existing application",
				"error", err,
			)
			return err
		}

		configDiagnostics.recordReloadAccepted(time.Now())
		slog.Info("Configuration reload accepted")
		if candidateConfig.Server.ConfigInspector.Editor.httpEditingEnabled() && !active.Config.Server.ConfigInspector.Editor.httpEditingEnabled() {
			warnConfigEditorHTTP()
		}
		reloadGuard.initialize(generation.runtime.app)
		generation.completeReload(previousRuntime)
		return nil
	}

	onErr := func(err error) {
		var reloadErr *configWatcherReloadError
		if errors.As(err, &reloadErr) {
			configDiagnostics.recordReloadAttempt(time.Now())
			configDiagnostics.recordReloadRejected(err)
			if active := server.activeApplication.Load(); active != nil {
				active.rejectInspectorSource(nil)
			}
			logConfigDiagnostic(
				slog.LevelWarn,
				"Configuration reload rejected before validation; keeping existing application",
				err,
			)
			return
		}

		slog.Error("Error watching configuration files", "error", err)
	}

	stopWatching, watchErr := watchConfigFiles(
		configPath,
		parsedConfig,
		onChange,
		onErr,
		configWatchOptions{
			inspect: func() bool {
				return generation.runtime.app.Config.Server.ConfigInspector.Enabled
			},
			coordinate:  generation.coordinate,
			watchStatus: editor.watching.Store,
			consume:     editor.observe,
			guard: func(observe func() error) error {
				guard, err := editor.guardReload(generation.runtime.app)
				if err != nil {
					if !errors.Is(err, errConfigEditConflict) {
						onErr(&configWatcherReloadError{cause: err})
					}
					return err
				}
				defer guard.close()
				reloadGuard = guard
				return observe()
			},
		},
	)
	generation.coordinate(func() { editor.initialize(generation.runtime.app) })
	if watchErr != nil {
		slog.Warn(
			"Failed to start configuration file watcher; configuration changes require a manual restart",
			"error", watchErr,
		)
	}

	signalCtx, stopSignals := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stopSignals()

	var serveErr error
	select {
	case serveErr = <-exitChannel:
	case <-signalCtx.Done():
		slog.Info("Shutdown signal received")
	}

	if watchErr == nil {
		editor.watching.Store(false)
		if err := stopWatching(); err != nil {
			slog.Warn("Failed to stop configuration file watcher", "error", err)
		}
	}
	generation.coordinate(func() { generation.runtime.stop() })

	if err := server.shutdown(); err != nil {
		if serveErr != nil {
			return errors.Join(serveErr, err)
		}
		return fmt.Errorf("shutting down server: %w", err)
	}

	if serveErr != nil {
		return serveErr
	}

	slog.Info("Server stopped")
	return nil
}

func reportExitError(exitChannel chan<- error, err error) {
	select {
	case exitChannel <- err:
	default:
	}
}

func warnConfigEditorHTTP() {
	slog.Warn("HTTP configuration editing is enabled; credentials and changes can be intercepted or modified in transit. HTTPS is recommended.")
}
