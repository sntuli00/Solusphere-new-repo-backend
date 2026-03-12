package services

import (
	"context"
	"errors" // <--- CRITICAL: Added for robust AWS error checking (errors.As)
	"fmt"
	"log"
	"os"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/rekognition"
	"github.com/aws/aws-sdk-go-v2/service/rekognition/types" // CRITICAL: Contains error type definitions
)

type RekognitionService struct {
	Client   *rekognition.Client
	S3Bucket string
}

func NewRekognitionService() *RekognitionService {
	// 1. Get S3 Bucket Name
	bucket := os.Getenv("AWS_BUCKET_NAME")
	if bucket == "" {
		log.Fatal("AWS_BUCKET_NAME is not set")
	}

	// 2. Load AWS Configuration
	cfg, err := config.LoadDefaultConfig(context.TODO())
	if err != nil {
		log.Fatalf("Failed to load AWS config: %v", err)
	}

	// 3. Create Rekognition Client
	client := rekognition.NewFromConfig(cfg)

	return &RekognitionService{
		Client:   client,
		S3Bucket: bucket,
	}
}

// ensureCollectionExists checks if a collection exists and creates it if it doesn't.
func (r *RekognitionService) ensureCollectionExists(collectionID string) error {
	// Check if the collection exists
	_, err := r.Client.DescribeCollection(context.TODO(), &rekognition.DescribeCollectionInput{
		CollectionId: aws.String(collectionID),
	})

	if err == nil {
		return nil // Collection already exists
	}

	// === FIX: Robust AWS SDK V2 error check using errors.As ===

	// Define a variable to catch the specific modeled error type from AWS.
	var nfErr *types.ResourceNotFoundException

	// Use errors.As to safely check if the returned error (err) contains the specific AWS type.
	if errors.As(err, &nfErr) {
		// The error is ResourceNotFoundException, so we proceed to create the collection.
		log.Printf("Collection %s not found. Creating it now...", collectionID)
		_, createErr := r.Client.CreateCollection(context.TODO(), &rekognition.CreateCollectionInput{
			CollectionId: aws.String(collectionID),
		})
		return createErr
	}

	// If the error is NOT ResourceNotFoundException (e.g., AccessDeniedException), return it.
	return fmt.Errorf("failed to describe collection %s: %w", collectionID, err)
}

// IndexFaces uploads the S3 object to the Rekognition Collection for indexing.
func (r *RekognitionService) IndexFaces(collectionID string, s3Key string, externalImageID string) (*rekognition.IndexFacesOutput, error) {
	// 1. Ensure the Collection exists
	if err := r.ensureCollectionExists(collectionID); err != nil {
		return nil, fmt.Errorf("failed to ensure collection exists: %w", err)
	}

	// 2. Prepare the IndexFaces input (references the image in S3)
	input := &rekognition.IndexFacesInput{
		CollectionId: aws.String(collectionID),
		Image: &types.Image{
			S3Object: &types.S3Object{
				Bucket: aws.String(r.S3Bucket),
				Name:   aws.String(s3Key),
			},
		},
		ExternalImageId: aws.String(externalImageID), // User ID (e.g., "5")
		MaxFaces:        aws.Int32(1),
	}

	// 3. Call the Rekognition API
	resp, err := r.Client.IndexFaces(context.TODO(), input)
	if err != nil {
		return nil, fmt.Errorf("rekognition index faces API error: %w", err)
	}

	if len(resp.FaceRecords) == 0 {
		return nil, fmt.Errorf("no face indexed. Unindexed reasons: %+v", resp.UnindexedFaces)
	}

	return resp, nil
}

// SearchCollectionByImage searches a Rekognition Collection using a new face image (bytes).
func (r *RekognitionService) SearchCollectionByImage(
	collectionID string,
	faceBytes []byte,
) (*rekognition.SearchFacesByImageOutput, error) {

	input := &rekognition.SearchFacesByImageInput{
		CollectionId: aws.String(collectionID),
		Image: &types.Image{
			Bytes: faceBytes, // The new face image from the user
		},
		FaceMatchThreshold: aws.Float32(80), // Only return matches >= 80%
		MaxFaces:           aws.Int32(1),
	}

	resp, err := r.Client.SearchFacesByImage(context.TODO(), input)

	if err != nil {
		// FINAL DEBUG STEP: Log the detailed error
		log.Printf("ERROR: Rekognition SearchFacesByImage failed for collection '%s'. Details: %v", collectionID, err)
		return nil, fmt.Errorf("rekognition search faces by image API error: %w", err)
	}

	return resp, nil
}
