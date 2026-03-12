package main

import (
	"log"
	"os"
	"solusphere_backend/database"
	"solusphere_backend/handlers"
	"solusphere_backend/middleware"
	"solusphere_backend/models"
	"solusphere_backend/services"

	"time"

	"github.com/gin-contrib/cors"
	"github.com/gin-gonic/gin"
	"github.com/joho/godotenv"
)

func main() {
	// Load .env first
	if err := godotenv.Load(); err != nil {
		log.Println("No .env file found, using environment variables")
	}

	// Initialize DB
	database.InitDB()
	defer database.DB.Close()

	// Run database migrations
	if err := database.RunMigrations(database.DB); err != nil {
		log.Fatalf("Failed to run migrations: %v", err)
	}

	// Initialize AWS services
	if err := models.InitAWS(); err != nil {
		log.Fatalf("Failed to initialize AWS clients: %v", err)
	}
	log.Println("AWS S3 and Rekognition clients initialized successfully.")

	// Initialize services
	rekogSvc := services.NewRekognitionService()

	// Initialize Gemini for chat (simple API)
	services.InitGemini()
	log.Println("Gemini chat service initialized.")

	// Initialize Gemini Service
	geminiService, err := services.NewGeminiService(os.Getenv("GEMINI_API_KEY"))
	if err != nil {
		log.Printf("Warning: Failed to initialize Gemini service: %v", err)
	} else {
		defer geminiService.Close()
		log.Println("Gemini service initialized successfully.")
	}

	// Initialize PDF Processor
	pdfProcessor := services.NewPDFProcessor(geminiService)

	// Initialize Upload Service
	uploadDir := os.Getenv("UPLOAD_DIR")
	if uploadDir == "" {
		uploadDir = "./uploads"
	}
	uploadService := services.NewUploadService(uploadDir)

	// Initialize BPO Analysis Handler
	bpoHandler := handlers.NewBPOAnalysisHandler(database.DB, pdfProcessor, uploadService)

	// Create Gin router
	r := gin.Default()

	// CORS configuration
	r.Use(cors.New(cors.Config{
		AllowOrigins:     []string{"http://localhost:5173", "http://localhost:3000"},
		AllowMethods:     []string{"GET", "POST", "PUT", "DELETE", "OPTIONS", "PATCH"},
		AllowHeaders:     []string{"Origin", "Authorization", "Content-Type", "X-Requested-With"},
		ExposeHeaders:    []string{"Content-Length"},
		AllowCredentials: true,
		MaxAge:           12 * time.Hour,
	}))

	// Add request logging middleware
	r.Use(func(c *gin.Context) {
		start := time.Now()
		c.Next()
		duration := time.Since(start)
		log.Printf("%s %s %d %v", c.Request.Method, c.Request.URL.Path, c.Writer.Status(), duration)
	})

	// Public routes
	public := r.Group("/api/auth")
	{
		public.POST("/register", handlers.Register)
		public.POST("/login", handlers.Login)
		public.POST("/face-login", handlers.FaceLogin(rekogSvc))
	}

	// Protected routes
	protected := r.Group("/api")
	protected.Use(middleware.AuthMiddleware())
	{
		// User routes
		protected.GET("/profile", handlers.Profile)

		// Helpdesk routes
		protected.POST("/helpdesk", handlers.SubmitTicketHandler)
		protected.POST("/helpdesk-chat", handlers.HelpdeskChatHandler)

		// Chatbot route
		protected.POST("/chatbot", handlers.ChatbotHandler(os.Getenv("GEMINI_API_KEY")))

		// BPO Analysis routes
		bpo := protected.Group("/bpo")
		{
			bpo.POST("/analyze-pdf", bpoHandler.UploadAndAnalyzePDF)
			bpo.GET("/analysis/:id", bpoHandler.GetAnalysisResult)
			bpo.GET("/analyses", bpoHandler.ListAnalyses)
			bpo.DELETE("/analysis/:id", bpoHandler.DeleteAnalysis)
		}

		// File upload routes
		protected.POST("/upload", handlers.UploadHandler)
	}

	// Health check
	r.GET("/health", func(c *gin.Context) {
		// Check database connection
		dbStatus := "healthy"
		if err := database.DB.Ping(); err != nil {
			dbStatus = "unhealthy"
		}

		c.JSON(200, gin.H{
			"message":    "Server is running",
			"timestamp":  time.Now().Format(time.RFC3339),
			"database":   dbStatus,
			"aws_status": "initialized",
		})
	})

	// Start server
	port := os.Getenv("PORT")
	if port == "" {
		port = "8080"
	}

	log.Printf("Server starting on port %s", port)
	log.Printf("Environment: %s", gin.Mode())

	if err := r.Run(":" + port); err != nil {
		log.Fatalf("Failed to start server: %v", err)
	}
}