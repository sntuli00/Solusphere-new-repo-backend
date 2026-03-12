package models

import (
	"bytes"
	"context"
	"database/sql"
	"fmt"
	"log"
	"os"

	"mime/multipart"

	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/feature/s3/manager"

	"github.com/aws/aws-sdk-go-v2/service/rekognition"
	rekognitionTypes "github.com/aws/aws-sdk-go-v2/service/rekognition/types" // <-- NEW: Import types to fix compiler errors
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/joho/godotenv"
)

var (
	S3Client   *s3.Client
	S3Uploader *manager.Uploader
	RekClient  *rekognition.Client
	BucketName string
	DB         *sql.DB // ✅ Make sure your DB is initialized globally somewhere
)

// InitAWS initializes the S3 and Rekognition clients using the default config and region from environment variables.
func InitAWS() error {
	err := godotenv.Load()
	if err != nil {
		log.Println("Warning: .env file not found, using environment variables")
	}

	BucketName = os.Getenv("AWS_BUCKET_NAME")
	if BucketName == "" {
		return fmt.Errorf("AWS_BUCKET_NAME not set")
	}

	cfg, err := config.LoadDefaultConfig(context.TODO(),
		config.WithRegion(os.Getenv("AWS_REGION")),
	)
	if err != nil {
		return err
	}

	// Initialize S3 Clients
	S3Client = s3.NewFromConfig(cfg)
	S3Uploader = manager.NewUploader(S3Client)

	// Initialize Rekognition Client
	RekClient = rekognition.NewFromConfig(cfg)

	return nil
}

// UploadFace handles uploading the image to S3 and then indexing the face in AWS Rekognition.
func UploadFace(db *sql.DB, fileHeader *multipart.FileHeader, userID int) (string, error) {
	if db == nil {
		return "", fmt.Errorf("database connection is nil")
	}

	// Read file bytes
	file, err := fileHeader.Open()
	if err != nil {
		return "", err
	}
	defer file.Close()

	buf := new(bytes.Buffer)
	_, err = buf.ReadFrom(file)
	if err != nil {
		return "", err
	}

	// Upload to S3
	key := fmt.Sprintf("faces/%d/face_%d_%d.jpg", userID, time.Now().Unix(), userID)
	result, err := S3Uploader.Upload(context.TODO(), &s3.PutObjectInput{
		Bucket: aws.String(BucketName),
		Key:    aws.String(key),
		Body:   bytes.NewReader(buf.Bytes()),
		ACL:    "public-read",
	})
	if err != nil {
		return "", err
	}

	imageURL := result.Location

	// Save in database
	query := `
        INSERT INTO user_faces (user_id, image_url, status)
        VALUES (?, ?, TRUE)
        ON DUPLICATE KEY UPDATE image_url = VALUES(image_url), status = VALUES(status);
    `
	_, err = db.Exec(query, userID, imageURL)
	if err != nil {
		return "", fmt.Errorf("failed to save face in database: %v", err)
	}

	// -------------------------------
	// Index face in Rekognition
	// -------------------------------
	_, err = RekClient.IndexFaces(context.TODO(), &rekognition.IndexFacesInput{
		CollectionId: aws.String("solusphere_user_faces_index"),
		Image: &rekognitionTypes.Image{ // <-- FIX 1: Used rekognitionTypes.Image
			Bytes: buf.Bytes(), // use the uploaded file bytes
		},
		ExternalImageId:     aws.String(fmt.Sprintf("%d", userID)),
		DetectionAttributes: []rekognitionTypes.Attribute{}, // <-- FIX 2: Used []rekognitionTypes.Attribute{}
	})
	if err != nil {
		return "", fmt.Errorf("failed to index face in Rekognition: %v", err)
	}

	return imageURL, nil
}
