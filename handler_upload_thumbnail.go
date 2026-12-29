package main

import (
	"crypto/rand"
	"encoding/base64"
	"fmt"
	"io"
	"mime"
	"net/http"
	"os"
	"path/filepath"

	"github.com/bootdotdev/learn-file-storage-s3-golang-starter/internal/auth"
	"github.com/google/uuid"
)

func (cfg *apiConfig) handlerUploadThumbnail(writer http.ResponseWriter, req *http.Request) {
	videoIDString := req.PathValue("videoID")
	videoID, err := uuid.Parse(videoIDString)
	if err != nil {
		respondWithError(writer, http.StatusBadRequest, "Invalid ID", err)
		return
	}

	token, err := auth.GetBearerToken(req.Header)
	if err != nil {
		respondWithError(writer, http.StatusUnauthorized, "Couldn't find JWT", err)
		return
	}

	userID, err := auth.ValidateJWT(token, cfg.jwtSecret)
	if err != nil {
		respondWithError(writer, http.StatusUnauthorized, "Couldn't validate JWT", err)
		return
	}

	fmt.Println("uploading thumbnail for video", videoID, "by user", userID)

	// note: ~10mb cap
	const maxMemory = 10 << 20

	if err := req.ParseMultipartForm(maxMemory); err != nil {
		respondWithError(writer, http.StatusBadRequest, "Error while parsing multipart data", err)
		return
	}

	multipartFile, headers, err := req.FormFile("thumbnail")
	if err != nil {
		respondWithError(writer, http.StatusBadRequest, "Error while parsing form file", err)
		return
	}
	defer multipartFile.Close()

	mediaType := headers.Header.Get("Content-Type")
	if mediaType == "" {
		respondWithError(writer, http.StatusBadGateway, "Error while parsing, missing Content-Type header", err)
		return
	}

	parsedMediaType, _, err := mime.ParseMediaType(mediaType)
	if err != nil {
		respondWithError(writer, http.StatusBadRequest, "Error while parsing Content-Type header", err)
		return
	}

	if !(parsedMediaType == "image/png" || parsedMediaType == "image/jpeg") {
		respondWithError(writer, http.StatusUnsupportedMediaType, "Unsupported media type for upload", err)
		return
	}

	extensions, err := mime.ExtensionsByType(parsedMediaType)
	if err != nil || len(extensions) == 0 {
		respondWithError(writer, http.StatusBadRequest, "Unsupported Content-Type header", err)
		return
	}
	extension := extensions[0]

	video, err := cfg.db.GetVideo(videoID)
	if err != nil {
		respondWithError(writer, http.StatusInternalServerError, "Error while getting video", err)
		return
	}
	if video.ID == uuid.Nil {
		respondWithError(writer, http.StatusNotFound, "Video not found", nil)
		return
	}
	if video.UserID != userID {
		respondWithError(writer, http.StatusUnauthorized, "User is not the video owner", nil)
		return
	}

	randomBytes := make([]byte, 32)
	if _, err := rand.Read(randomBytes); err != nil {
		respondWithError(writer, http.StatusInternalServerError, "Error while generating random file name", err)
		return
	}
	fileName := base64.RawURLEncoding.EncodeToString(randomBytes) + extension

	filePath := filepath.Join(cfg.assetsRoot, fileName)
	destinationFile, err := os.Create(filePath)
	if err != nil {
		respondWithError(writer, http.StatusInternalServerError, "Error while creating thumbnail file", err)
		return
	}

	if _, err := io.Copy(destinationFile, multipartFile); err != nil {
		destinationFile.Close()
		respondWithError(writer, http.StatusInternalServerError, "Error while saving thumbnail file", err)
		return
	}
	if err := destinationFile.Close(); err != nil {
		respondWithError(writer, http.StatusInternalServerError, "Error while closing thumbnail file", err)
		return
	}

	thumbnailURL := fmt.Sprintf("http://localhost:%s/assets/%s", cfg.port, fileName)
	video.ThumbnailURL = &thumbnailURL
	if err := cfg.db.UpdateVideo(video); err != nil {
		respondWithError(writer, http.StatusInternalServerError, "Error while updating video", err)
		return
	}

	respondWithJSON(writer, http.StatusOK, video)
}
