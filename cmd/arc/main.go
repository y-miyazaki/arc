// Package main is the entry point for the arc application.
package main

import (
	"cmp"
	"context"
	"encoding/csv"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/aws/aws-sdk-go-v2/service/account"
	"github.com/urfave/cli/v3"

	"github.com/y-miyazaki/arc/internal/aws"
	"github.com/y-miyazaki/arc/internal/aws/helpers"
	"github.com/y-miyazaki/arc/internal/aws/resources"
	"github.com/y-miyazaki/arc/internal/exporter"
	"github.com/y-miyazaki/go-common/pkg/logger"
	"github.com/y-miyazaki/go-common/pkg/utils/aws/validation"
)

// Version information (set by GoReleaser during build)
const (
	// DefaultDirPerm is the default directory permission
	DefaultDirPerm = 0o750
	// DefaultExecutionTimeout is the default upper bound for a single arc run.
	DefaultExecutionTimeout = 30 * time.Minute
	// DefaultMaxConcurrency is the default maximum number of concurrent AWS API requests
	DefaultMaxConcurrency = 5
	// GlobalServiceRegion is the region used for global services (IAM, S3, CloudFront, etc.)
	GlobalServiceRegion = "us-east-1"
	// LogKeyCategory is the log key for category
	LogKeyCategory = "category"
	// LogKeyError is the log key for error
	LogKeyError = "error"
	// LogKeyFile is the log key for file
	LogKeyFile = "file"
	// LogKeyRegion is the log key for region
	LogKeyRegion = "region"
)

var (
	ErrInvalidOutputPath = errors.New("invalid output file path")

	version = "v1.0.18"
)

// CollectionError wraps per-category errors so callers can inspect details while
// keeping the top-level error message relatively static for better error handling.
type CollectionError struct {
	Details map[string][]CollectionFailure
}

// CollectionFailure holds a failed category collection attempt for one region.
type CollectionFailure struct {
	Err    error
	Region string
}

// CollectionOptions holds the configuration for resource collection
type CollectionOptions struct {
	Region         string
	Profile        string
	OutputDir      string
	Categories     string
	HTML           bool
	MaxConcurrency int
	Timeout        time.Duration
}

// collectionResult holds the result of collecting resources for a category
type collectionResult struct {
	err       error
	category  string
	region    string
	resources []resources.Resource
}

// main initializes and runs the CLI application for collecting AWS resources.
func main() {
	// Create CLI app with basic configuration
	app := &cli.Command{
		Name:    "arc",
		Usage:   "Collect AWS resources and output to CSV",
		Version: version,
		Flags: []cli.Flag{
			&cli.BoolFlag{
				Name:  "verbose",
				Usage: "Enable verbose output",
			},
			&cli.StringFlag{
				Name:    "region",
				Aliases: []string{"r"},
				Usage:   "AWS region(s) to use (comma-separated list accepted). The first region is used as the primary region for API client initialization",
				Sources: cli.EnvVars("AWS_DEFAULT_REGION"),
				Value:   "ap-northeast-1",
			},
			&cli.StringFlag{
				Name:    "profile",
				Usage:   "AWS profile to use",
				Sources: cli.EnvVars("AWS_PROFILE"),
			},
			&cli.StringFlag{
				Name:    "output-dir",
				Aliases: []string{"D"},
				Usage:   "Base output directory",
				Value:   "./output",
			},
			&cli.StringFlag{
				Name:    "categories",
				Aliases: []string{"c"},
				Usage:   "Comma-separated list of categories to collect (e.g. 'acm,ec2,cloudfront')",
			},
			&cli.BoolFlag{
				Name:    "html",
				Aliases: []string{"H"},
				Usage:   "Generate HTML index",
			},
			&cli.IntFlag{
				Name:    "concurrency",
				Aliases: []string{"C"},
				Usage:   "Maximum number of concurrent AWS API requests",
				Value:   DefaultMaxConcurrency,
			},
			&cli.DurationFlag{
				Name:  "timeout",
				Usage: "Maximum total execution time (for example: 5m, 30m, 1h). Set 0 to disable",
				Value: DefaultExecutionTimeout,
			},
		},
		Action: func(c context.Context, cmd *cli.Command) error {
			// Set up logger based on verbose flag
			logLevel := slog.LevelInfo
			if cmd.Bool("verbose") {
				logLevel = slog.LevelDebug
			}
			l := logger.NewSlogLogger(&logger.SlogConfig{
				Level:  logLevel,
				Format: "text",
			})

			// Extract command-line arguments
			region := cmd.String("region")
			profile := cmd.String("profile")
			outputDir := cmd.String("output-dir")
			categories := cmd.String("categories")
			html := cmd.Bool("html")
			concurrency := cmd.Int("concurrency")
			timeout := cmd.Duration("timeout")
			ctx, cancel := createRunContext(c, timeout)
			defer cancel()

			// Create collection options
			opts := &CollectionOptions{
				Region:         region,
				Profile:        profile,
				OutputDir:      outputDir,
				Categories:     categories,
				HTML:           html,
				MaxConcurrency: concurrency,
				Timeout:        timeout,
			}

			if timeout > 0 {
				l.Info("Execution timeout enabled", "timeout", timeout.String())
			}

			// Run the collection logic
			return runCollection(ctx, l, opts)
		},
	}

	// Run the CLI app and handle any errors
	if err := app.Run(context.Background(), os.Args); err != nil {
		// Create a default logger for fatal errors
		defaultLogger := logger.NewSlogLogger(nil)
		defaultLogger.Error("Application failed", "error", err)
		os.Exit(1)
	}
}

func (ce CollectionError) Error() string {
	if len(ce.Details) == 0 {
		return "failed to collect one or more categories"
	}
	keys := make([]string, 0, len(ce.Details))
	for k := range ce.Details {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return "failed to collect one or more categories: " + strings.Join(keys, ", ")
}

// collectResources runs collectors across regions and returns a map of the collected
// results per category and a map of per-category errors for collectors that failed
// in whole or in part (a category can be in both maps).
// The caller can decide how to handle partial failures; this function will not
// stop on first error in order to try to gather as many successful results as
// possible.
//
// Note: Collectors must be initialized with AWS clients before calling this function.
func collectResources(ctx context.Context, l *logger.SlogLogger, collectors map[string]resources.Collector, regionsToCheck []string, opts *CollectionOptions) (map[string]collectionResult, map[string][]CollectionFailure) {
	// Collect resources in parallel using goroutines
	// For each region and collector combination
	var wg sync.WaitGroup
	resultsChan := make(chan collectionResult, len(collectors)*len(regionsToCheck))
	// Semaphore to limit concurrent requests
	concurrency := opts.MaxConcurrency
	if concurrency <= 0 {
		concurrency = DefaultMaxConcurrency
	}
	semaphore := make(chan struct{}, concurrency)

	for name, collector := range collectors {
		for _, regionToCheck := range regionsToCheck {
			wg.Add(1)
			go func(name string, collector resources.Collector, reg string) {
				defer wg.Done()

				// Acquire semaphore, but stop waiting immediately when the parent context is canceled.
				select {
				case semaphore <- struct{}{}:
					defer func() { <-semaphore }() // Release semaphore
				case <-ctx.Done():
					resultsChan <- collectionResult{category: name, region: reg, err: ctx.Err()}
					return
				}

				if err := ctx.Err(); err != nil {
					resultsChan <- collectionResult{category: name, region: reg, err: err}
					return
				}

				l.Info("Collecting resources", LogKeyCategory, name, LogKeyRegion, reg)
				res, collectErr := collector.Collect(ctx, reg)
				resultsChan <- collectionResult{
					category:  name,
					region:    reg,
					resources: res,
					err:       collectErr,
				}
			}(name, collector, regionToCheck)
		}
	}

	// Close channel when all goroutines are done
	go func() {
		wg.Wait()
		close(resultsChan)
	}()

	// Collect all results and merge resources from multiple regions
	categoryResults := make(map[string]collectionResult)
	failed := make(map[string][]CollectionFailure)
	for result := range resultsChan {
		if result.err != nil {
			// track failures per category so caller can act on partial failures;
			// resources collected before or despite the failure are still written
			l.Error("Error collecting resources", LogKeyCategory, result.category, LogKeyRegion, result.region, LogKeyError, result.err)
			failed[result.category] = append(failed[result.category], CollectionFailure{
				Err:    result.err,
				Region: result.region,
			})
			if len(result.resources) == 0 {
				continue
			}
		}
		// Merge resources from multiple regions
		if existing, ok := categoryResults[result.category]; ok {
			existing.resources = append(existing.resources, result.resources...)
			categoryResults[result.category] = existing
		} else {
			categoryResults[result.category] = result
		}
	}

	return categoryResults, failed
}

// createRunContext returns a context canceled by OS signals and, optionally, by timeout.
func createRunContext(parent context.Context, timeout time.Duration) (context.Context, context.CancelFunc) {
	signalCtx, stop := signal.NotifyContext(parent, os.Interrupt, syscall.SIGTERM)
	if timeout <= 0 {
		return signalCtx, stop
	}

	timeoutCtx, cancel := context.WithTimeout(signalCtx, timeout)
	return timeoutCtx, func() {
		cancel()
		stop()
	}
}

// initializeRegions returns the list of regions to check based on the
// user-provided list. It preserves order, deduplicates and ensures the
// GlobalServiceRegion is present.
func initializeRegions(userRegions []string) []string {
	seen := make(map[string]struct{})
	var out []string
	for _, r := range userRegions {
		if r == "" {
			continue
		}
		if _, ok := seen[r]; ok {
			continue
		}
		seen[r] = struct{}{}
		out = append(out, r)
	}
	if _, ok := seen[GlobalServiceRegion]; !ok {
		out = append(out, GlobalServiceRegion)
	}
	return out
}

// parseCommaList splits a comma-separated string and trims spaces, returning
// only non-empty elements in order.
func parseCommaList(s string) []string {
	if s == "" {
		return nil
	}
	parts := strings.Split(s, ",")
	var out []string
	seen := make(map[string]struct{})
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		if _, ok := seen[p]; ok {
			continue
		}
		seen[p] = struct{}{}
		out = append(out, p)
	}
	return out
}

func selectCollectors(all map[string]resources.Collector, categoryStr string) (map[string]resources.Collector, []string) {
	if categoryStr == "" {
		return all, nil
	}
	selected := make(map[string]resources.Collector)
	var unknown []string
	for _, cat := range parseCommaList(categoryStr) {
		if collector, exists := all[cat]; exists {
			selected[cat] = collector
			continue
		}
		unknown = append(unknown, cat)
	}
	return selected, unknown
}

func resolveResourcesDir(outputDir, accountID string) (string, error) {
	if strings.TrimSpace(outputDir) == "" || strings.ContainsRune(outputDir, 0) {
		return "", fmt.Errorf("%w: output directory", ErrInvalidOutputPath)
	}
	if accountID == "" || strings.ContainsRune(accountID, 0) || strings.Contains(accountID, "..") || strings.ContainsAny(accountID, `/\`) {
		return "", fmt.Errorf("%w: account id", ErrInvalidOutputPath)
	}
	return filepath.Join(filepath.Clean(outputDir), accountID, "resources"), nil
}

func writeCategoryCSVFile(path string, list []resources.Resource, cols []resources.Column) error {
	catFile, err := os.Create(path) //nolint:gosec // G304 - path is controlled and sanitized
	if err != nil {
		return fmt.Errorf("failed to create category csv: %w", err)
	}
	writeErr := exporter.WriteCSV(catFile, list, cols)
	closeErr := catFile.Close()
	if writeErr != nil {
		return fmt.Errorf("failed to write category csv: %w", writeErr)
	}
	if closeErr != nil {
		return fmt.Errorf("failed to close category csv: %w", closeErr)
	}
	return nil
}

// runCollection executes the main resource collection logic
func runCollection(ctx context.Context, l *logger.SlogLogger, opts *CollectionOptions) error {
	region := opts.Region
	profile := opts.Profile
	outputDir := opts.OutputDir
	categoryStr := opts.Categories
	html := opts.HTML

	// Parse regions (allow comma-separated list). The first region is used
	// to initialize the AWS config (primary region). The full list will be
	// expanded with GlobalServiceRegion when collecting.
	userRegions := parseCommaList(region)
	if len(userRegions) == 0 {
		userRegions = []string{"ap-northeast-1"}
	}

	// Initialize AWS Config with the primary region (first in the list) and profile
	primaryRegion := userRegions[0]
	cfg, err := aws.NewConfig(ctx, primaryRegion, profile)
	if err != nil {
		return fmt.Errorf("failed to load aws config: %w", err)
	}

	// Check AWS credentials before any AWS API usage
	l.Info("Checking AWS credentials...")
	identity, err := validation.CheckAWSCredentials(ctx, &cfg)
	if err != nil {
		return fmt.Errorf("aws credentials check failed: %w", err)
	}
	l.Info("AWS identity", "identity", identity)

	// Extract account ID from identity ARN
	accountID, err := helpers.ExtractAccountID(identity)
	if err != nil {
		return fmt.Errorf("failed to extract account ID from ARN: %w", err)
	}
	l.Info("Account ID", "accountID", accountID)

	// Create output directory structure: {outputDir}/{accountID}/resources
	resourcesDir, pathErr := resolveResourcesDir(outputDir, accountID)
	if pathErr != nil {
		return fmt.Errorf("invalid output path: %w", pathErr)
	}
	if mkdirErr := os.MkdirAll(resourcesDir, DefaultDirPerm); mkdirErr != nil {
		return fmt.Errorf("failed to create output directory: %w", mkdirErr)
	}

	// Initialize regions to check (support multiple regions and always include GlobalServiceRegion)
	regionsToCheck := initializeRegions(userRegions)
	l.Info("Regions to check", "regions", regionsToCheck)

	// Initialize collectors with AWS clients for all regions
	if initErr := resources.InitializeCollectors(&cfg, regionsToCheck); initErr != nil {
		return fmt.Errorf("failed to initialize collectors: %w", initErr)
	}

	// Iterate over registered collectors
	// Filter by categories if specified
	collectors, unknownCategories := selectCollectors(resources.GetCollectors(), categoryStr)
	for _, cat := range unknownCategories {
		l.Warn("Unknown category specified", "category", cat)
	}

	// Collect resources from all collectors and regions
	categoryResults, failedCategories := collectResources(ctx, l, collectors, regionsToCheck, opts)

	// Sort categories by name for deterministic output
	var categories []string
	for category := range categoryResults {
		categories = append(categories, category)
	}
	slices.Sort(categories)

	// Sort resources within each category if sorting is enabled
	for category := range categoryResults {
		result := categoryResults[category]
		collector := collectors[category]
		if collector.ShouldSort() {
			slices.SortFunc(result.resources, func(a, b resources.Resource) int {
				// Sort by: Region, SubCategory1, SubCategory2, Name
				if order := cmp.Compare(a.Region, b.Region); order != 0 {
					return order
				}
				if order := cmp.Compare(a.SubCategory1, b.SubCategory1); order != 0 {
					return order
				}
				if order := cmp.Compare(a.SubCategory2, b.SubCategory2); order != 0 {
					return order
				}
				if order := cmp.Compare(a.SubCategory3, b.SubCategory3); order != 0 {
					return order
				}
				return cmp.Compare(a.Name, b.Name)
			})
			categoryResults[category] = result
		}
	}

	// Write all.csv by directly combining results (no intermediate file read needed)
	allCSVPath := filepath.Join(resourcesDir, "all.csv")
	allCSVPath = filepath.Clean(allCSVPath)
	l.Info("Writing all results to file", LogKeyFile, allCSVPath)
	allFile, createAllErr := os.Create(allCSVPath) // #nosec G304 - Path is controlled and sanitized
	if createAllErr != nil {
		return fmt.Errorf("failed to create all.csv: %w", createAllErr)
	}
	defer func() {
		if closeErr := allFile.Close(); closeErr != nil {
			l.Error("Failed to close all.csv", LogKeyError, closeErr)
		}
	}()

	// First, write per-category CSV files (one file per collector/category).
	for _, category := range categories {
		result := categoryResults[category]
		if len(result.resources) == 0 {
			continue
		}
		cols := collectors[category].GetColumns()
		categoryPath := filepath.Join(resourcesDir, category+".csv")
		if werr := writeCategoryCSVFile(categoryPath, result.resources, cols); werr != nil {
			l.Error("Failed to write category csv", LogKeyError, werr, LogKeyCategory, category, LogKeyFile, categoryPath)
			failedCategories[category] = append(failedCategories[category], CollectionFailure{
				Err:    werr,
				Region: "output",
			})
		}
	}

	// Write all.csv by merging all category CSV files in A-Z order.
	// Insert one blank line between each category (matching aws_get_resources.sh behavior).
	cw := csv.NewWriter(allFile)
	for idx, category := range categories {
		result := categoryResults[category]
		if len(result.resources) == 0 {
			continue
		}
		cols := collectors[category].GetColumns()

		// Write header for each category
		var headers []string
		for _, col := range cols {
			headers = append(headers, col.Header)
		}
		if writeErr := cw.Write(headers); writeErr != nil {
			return fmt.Errorf("failed to write all.csv header for category %s: %w", category, writeErr)
		}

		// Write data rows for this category
		for i := range result.resources {
			r := result.resources[i]
			var row []string
			for _, col := range cols {
				row = append(row, exporter.EscapeCSVFormula(col.Value(r)))
			}
			if writeErr := cw.Write(row); writeErr != nil {
				return fmt.Errorf("failed to write all.csv row for category %s: %w", category, writeErr)
			}
		}

		// Insert blank line between categories (except after the last category)
		if idx < len(categories)-1 {
			if writeErr := cw.Write([]string{""}); writeErr != nil {
				return fmt.Errorf("failed to write blank line in all.csv: %w", writeErr)
			}
		}
	}
	cw.Flush()
	if flushErr := cw.Error(); flushErr != nil {
		return fmt.Errorf("failed to flush all.csv: %w", flushErr)
	}

	if len(failedCategories) == 0 {
		l.Info("Collection completed successfully", "outputDir", resourcesDir)
	} else {
		l.Warn("Collection completed with category failures", "outputDir", resourcesDir, "failedCategories", len(failedCategories))
	}
	if html {
		accountDisplay := accountID
		accountClient := account.NewFromConfig(cfg)
		accountInfo, accountInfoErr := accountClient.GetAccountInformation(ctx, &account.GetAccountInformationInput{})
		if accountInfoErr != nil {
			l.Warn("Failed to resolve account name; fallback to account ID", LogKeyError, accountInfoErr, "accountID", accountID)
		} else if accountInfo.AccountName != nil {
			accountName := strings.TrimSpace(*accountInfo.AccountName)
			if accountName != "" {
				accountDisplay = fmt.Sprintf("%s(%s)", accountName, accountID)
			}
		}

		l.Info("Generating HTML index...")
		if htmlErr := exporter.GenerateHTML(ctx, outputDir, accountID, accountDisplay, "all.csv", categories); htmlErr != nil {
			return fmt.Errorf("failed to generate HTML: %w", htmlErr)
		}
		l.Info("HTML index generated successfully", "indexPath", filepath.Join(outputDir, accountID, "index.html"))
	}
	// If there were per-category failures, return an aggregated error so the
	// caller and CLI can surface partial failure state while outputs may still
	// contain successful results.
	if len(failedCategories) > 0 {
		// Build a deterministic list of failures
		var keys []string
		for k := range failedCategories {
			keys = append(keys, k)
		}
		slices.Sort(keys)
		// details are available in the returned error (CollectionError.Details)
		return fmt.Errorf("failed to collect categories: %w", CollectionError{Details: failedCategories})
	}

	return nil
}
