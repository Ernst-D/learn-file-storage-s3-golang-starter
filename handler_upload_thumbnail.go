package main

import (
	"fmt"
	"io"
	"net/http"

	"github.com/bootdotdev/learn-file-storage-s3-golang-starter/internal/auth"
	"github.com/google/uuid"
)

func (cfg *apiConfig) handlerUploadThumbnail(w http.ResponseWriter, r *http.Request) {
	videoIDString := r.PathValue("videoID")
	videoID, err := uuid.Parse(videoIDString)
	if err != nil {
		respondWithError(w, http.StatusBadRequest, "Invalid ID", err)
		return
	}

	token, err := auth.GetBearerToken(r.Header)
	if err != nil {
		respondWithError(w, http.StatusUnauthorized, "Couldn't find JWT", err)
		return
	}

	userID, err := auth.ValidateJWT(token, cfg.jwtSecret)
	if err != nil {
		respondWithError(w, http.StatusUnauthorized, "Couldn't validate JWT", err)
		return
	}

	fmt.Println("uploading thumbnail for video", videoID, "by user", userID)

	// note: ~10mb cap
	const maxMemory = 10 << 20

	if err := r.ParseMultipartForm(maxMemory); err != nil {
		respondWithError(w, http.StatusBadRequest, "Error while parsing multipart data", err)
		return
	}

	file, headers, err := r.FormFile("thumbnail")
	if err != nil {
		respondWithError(w, http.StatusBadRequest, "Error while parsing form file", err)
		return
	}
	defer file.Close()

	mt := headers.Header.Get("Content-Type")
	if mt == "" {
		respondWithError(w, http.StatusBadGateway, "Error while parsing, missing Content-Type header", err)
		return
	}

	d, err := io.ReadAll(file)
	if err != nil {
		respondWithError(w, http.StatusBadGateway, "Error while parsing, unable to read form file", err)
		return
	}

	videoThumbnails[videoID] = thumbnail{
		data:      d,
		mediaType: mt,
	}

	respondWithJSON(w, http.StatusOK, struct{}{})
}
