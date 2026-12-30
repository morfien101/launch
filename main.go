package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"os"
	"os/signal"
	"runtime"
	"strings"
	"syscall"

	// Pull in all available loggers.

	_ "github.com/morfien101/launch/processlogger/allloggers"
	"github.com/morfien101/launch/signalreplicator"

	"github.com/morfien101/launch/configfile"
	"github.com/morfien101/launch/internallogger"
	"github.com/morfien101/launch/processlogger"
	"github.com/morfien101/launch/processmanager"
)

var (
	// version and timestamp are expected to be passed in at build time.
	buildVersion   = "dev"
	buildTimestamp = ""
)

func main() {
	flagHelp := flag.Bool("h", false, "Shows this help menu.")
	flagVersion := flag.Bool("v", false, "Shows the version.")
	flagVersionExtended := flag.Bool("version", false, "Shows extended version numbering.")
	flagConfigExample := flag.Bool("example-config", false, "Displays and example configration.")
	flagConfigFilePath := flag.String("f", "/launch.yaml", "Location of the config file to read.")
	// Parse and process terminating flags
	flag.Parse()
	if *flagHelp {
		flag.PrintDefaults()
		return
	}
	if *flagVersion {
		fmt.Println(buildVersion)
		return
	}
	if *flagVersionExtended {
		fmt.Printf("Version: %s\nBuild time: %s\nGo version: %s\n", buildVersion, buildTimestamp, runtime.Version())
		return
	}
	if *flagConfigExample {
		out, err := configfile.ExampleConfigFile()
		if err != nil {
			fmt.Printf(`There was an error generating the configuration file example.
Please log an error with the maintainer.
The error was: %s`, err)
			os.Exit(1)
		}
		fmt.Println(out)
		return
	}

	signals := make(chan os.Signal, 16)
	signal.Notify(signals, syscall.SIGINT, syscall.SIGTERM, syscall.SIGHUP)
	runInit(signals)

	// Create a limited logger that will be thrown away once we fired up our actual loggers.
	loggers := processlogger.New(
		10,
		configfile.DefaultLoggerDetails{},
	)
	starterPMConfig := configfile.LoggingConfig{
		Engine: "console",
	}
	err := loggers.StartLoggers(configfile.Processes{}, starterPMConfig)
	if err != nil {
		fmt.Println(err)
	}
	pmlogger := internallogger.New(starterPMConfig, loggers)

	config, err := configfile.New(*flagConfigFilePath)
	if err != nil {
		pmlogger.Errorf("Failed to render the configuration. Error: %s", err)
		terminate(1, loggers)
	}

	ctx, cancel := context.WithCancelCause(context.Background())
	go func() {
		for sig := range signals {
			switch sig {
			case syscall.SIGHUP:
				signalreplicator.Send(sig)
			case syscall.SIGINT:
				cancel(processmanager.ErrInterrupt)
			default:
				cancel(context.Canceled)
			}
		}
	}()

	// Collect secrets
	// This can only use the temp logger because we can't yet start the
	// the full loggers. Some of them will require secrets from the collection
	// about to take place.
	pmlogger.Println("Attempting to collect secrets")
	err = collectSecrets(ctx, config.Processes.SecretProcess, pmlogger)
	if err != nil {
		pmlogger.Errorf("Failed to collect secrets. Error: %s\n", err)
		terminate(1, loggers)
	}

	// Render config again with secret values included
	pmlogger.Println("Rendering configuration again with secrets in place")
	config, err = configfile.New(*flagConfigFilePath)
	if err != nil {
		pmlogger.Errorf("Failed to render configuration after secret collection")
		terminate(1, loggers)
	}

	pmlogger.Println("Starting full loggers")

	// Start logging engines
	bootstrap := loggers
	loggers = processlogger.New(10, config.DefaultLoggerConfig)
	err = loggers.StartLoggers(config.Processes, config.ProcessManager.LoggerConfig)
	if err != nil {
		pmlogger.Errorf("Could not start full logging. Error: %s", err)
		bootstrap.Shutdown()
		terminate(1, loggers)
	}

	bootstrap.Shutdown()
	// Start the internal logger now that we know where to log to
	pmlogger = internallogger.New(config.ProcessManager.LoggerConfig, loggers)
	pmlogger.DebugOn(config.ProcessManager.DebugLogging)
	pmlogger.Debugln("Debugging logging for the process manager has been turned on")
	if config.ProcessManager.DebugOptions.PrintGeneratedConfig {
		pmlogger.Debugf("Configuration (values withheld): %d secret, %d init, %d main processes\n", len(config.Processes.SecretProcess), len(config.Processes.InitProcesses), len(config.Processes.MainProcesses))
	}

	// Get a new proccess manager
	pm := processmanager.NewWithContext(ctx, config.Processes, loggers, pmlogger)

	// Start init processes in order one by one
	if output, err := pm.RunInitProcesses(); err != nil {
		pmlogger.Errorf("An init process failed. Error: %s\n", err)
		pmlogger.Println(output)
		terminate(1, loggers)
	}

	// Start processes
	wait, err := pm.RunMainProcesses()
	if err != nil {
		pmlogger.Errorf("Something went wrong starting the main processes. Error: %s", err)
		terminate(1, loggers)
	}

	// Wait for processes to finish
	pmlogger.Debugln("Waiting for main processes to finish.")
	endMessage := <-wait
	pmlogger.Debugln("Finished waiting. Proceeding to shutdown loggers.")
	pmlogger.Println(endMessage)

	// Shutdown the loggers.
	terminate(pm.ExitCode(), loggers)
}

func collectSecrets(ctx context.Context, secretConfig []*configfile.SecretProcess, pmlogger *internallogger.InternalLogger) error {
	if len(secretConfig) == 0 {
		return nil
	}

	// Collect the secrets for each secret process.
	// Set the secrets after each completed process as following processes could rely on them.
	for _, secretProc := range secretConfig {
		if secretProc.Skip {
			continue
		}
		stdout, _, err := processmanager.RunSecretProcessContext(ctx, *secretProc, pmlogger)
		if err != nil {
			return fmt.Errorf("secret provider %s failed", secretProc.Name)
		}
		if strings.TrimSpace(stdout) == "" {
			continue
		}
		procsSecrets, err := convertSecretOutput(stdout)
		if err != nil {
			return fmt.Errorf("invalid JSON from secret provider %s", secretProc.Name)
		}
		if err := addEnvVars(procsSecrets); err != nil {
			return err
		}
	}
	return nil
}

func addEnvVars(envValues map[string]string) error {
	for key, value := range envValues {
		if err := os.Setenv(key, value); err != nil {
			return err
		}
	}
	return nil
}

func convertSecretOutput(input string) (map[string]string, error) {
	output := map[string]string{}
	err := json.Unmarshal([]byte(input), &output)
	return output, err
}

// terminate will flush the loggers and then exit with the passed in code.
// If the loggers fail then we have no choice but to spit to the console.
func terminate(exitcode int, loggers *processlogger.LogManager) {
	// Shutdown the loggers.
	if errs := loggers.Shutdown(); len(errs) > 0 {
		errString := func() string {
			es := []string{}
			for _, err := range errs {
				es = append(es, err.Error())
			}
			return strings.Join(es, ",")
		}
		log.Fatalf("Error shutting down loggers. Errors: %s", errString())
	}

	os.Exit(exitcode)
}
