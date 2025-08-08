package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"os"
	"strconv"
	"strings"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/joho/godotenv"
)

func main() {
	// Load .env file first to make environment variables available for flag defaults.
	err := godotenv.Load()
	if err != nil {
		log.Println("Warning: Could not load .env file. Relying on OS environment variables.")
	}
	// Read credentials from environment variables
	accountID := os.Getenv("R2_ACCOUNT_ID")
	accessKeyID := os.Getenv("R2_ACCESS_KEY_ID")
	accessKeySecret := os.Getenv("R2_SECRET_ACCESS_KEY")

	// Define and parse command-line flags
	bucketName := flag.String("bucket", os.Getenv("R2_BUCKET_NAME"), "R2 bucket name (can also be set via R2_BUCKET_NAME env var)")
	prefix := flag.String("prefix", "mainnet/latest", "Object prefix to list")
	maxHeightDiff := flag.Int("max-height-diff", 300, "Expected maximum difference between consecutive snapshot heights to detect anomalies")
	flag.Parse()

	if accountID == "" || accessKeyID == "" || accessKeySecret == "" || *bucketName == "" {
		log.Fatal("Please set R2_ACCOUNT_ID, R2_ACCESS_KEY_ID, R2_SECRET_ACCESS_KEY, and bucket name (via -bucket flag or R2_BUCKET_NAME env var)")
	}

	r2Resolver := aws.EndpointResolverWithOptionsFunc(func(service, region string, options ...interface{}) (aws.Endpoint, error) {
		return aws.Endpoint{
			URL: fmt.Sprintf("https://%s.r2.cloudflarestorage.com", accountID),
		}, nil
	})

	cfg, err := config.LoadDefaultConfig(context.Background(),
		config.WithEndpointResolverWithOptions(r2Resolver),
		config.WithCredentialsProvider(credentials.NewStaticCredentialsProvider(accessKeyID, accessKeySecret, "")),
		// Although R2 is region-less, the SDK requires a region to be set.
		// 'auto' is a common choice.
		config.WithRegion("auto"),
	)
	if err != nil {
		log.Fatalf("failed to load config: %v", err)
	}

	client := s3.NewFromConfig(cfg)

	fmt.Printf("Listing objects in bucket '%s' with prefix '%s'\n\n", *bucketName, *prefix)

	var continuationToken *string

	objectCount := 0
	previousHeight := 0
	heightDiff := 0

	for {
		input := &s3.ListObjectsV2Input{
			Bucket:            bucketName,
			ContinuationToken: continuationToken,
			Prefix:            prefix,
		}

		output, err := client.ListObjectsV2(context.Background(), input)
		if err != nil {
			log.Fatalf("failed to list objects: %v", err)
		}

		for _, object := range output.Contents {
			key := aws.ToString(object.Key)
			if strings.HasSuffix(key, ".forest.car.zst") {
				baseName := strings.TrimSuffix(key, ".forest.car.zst")
				parts := strings.Split(baseName, "_")

				// The last part should be the height number
				heightStr := parts[len(parts)-1]
				height, err := strconv.Atoi(heightStr)
				if err != nil {
					log.Printf("Warning: could not parse height from key %s: %v", key, err)
					continue
				}

				if previousHeight != 0 {
					heightDiff = height - previousHeight
					if heightDiff > *maxHeightDiff {
						fmt.Printf("- %s (%d bytes) -> Height Difference: %d (expected maximum %d)\n", key, object.Size, heightDiff, *maxHeightDiff)
						objectCount++
					}
				}
				previousHeight = height
			}
		}

		// The response is paginated. If IsTruncated is true, there are more
		// objects to list. The NextContinuationToken is used to get the next page.
		if !aws.ToBool(output.IsTruncated) {
			// No more pages, break the loop
			break
		}
		// Set the continuation token for the next iteration
		continuationToken = output.NextContinuationToken
	}

	fmt.Printf("\nFound %d objects in bucket %s with prefix %s.\n", objectCount, *bucketName, *prefix)
}
