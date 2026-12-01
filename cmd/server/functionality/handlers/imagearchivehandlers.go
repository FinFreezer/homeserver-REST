package handlers

import (
	"archive/zip"
	"fmt"
	"io"
	"log/slog"
	"math"
	"net/http"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/finfreezer/homeserver/cmd/server/functionality/utils"
)

// GET /api/streamarchive/{path...}
func (a *ApiConfig) StreamArchive(w http.ResponseWriter, r *http.Request) {
	type Response struct {
		Message string `json:"reply"`
	}
	requestPath := r.PathValue("path")
	requestedPage, err := strconv.Atoi(r.URL.Query().Get("Page"))
	if err != nil {
		utils.RespondWithError(w, 500, "Error finding page.", err, a.Logger)
	}
	var fullPath string
	//fullPath := filepath.Join(a.CurrentRoot, r.PathValue("path"))
	if strings.Contains(requestPath, a.CurrentRoot) {
		fullPath = r.PathValue("path")
	} else {
		fullPath = filepath.Join(a.CurrentRoot, r.PathValue("path"))
	}
	a.Logger.Debug(fmt.Sprintf("received a request to stream image archive at %s.\n", fullPath),
		slog.String("component", "streamarchive"))
	//fi, err := os.Stat(fullPath)
	fullPath, err = a.getRootPath(fullPath)
	if err != nil {
		a.Logger.Error("error reading file",
			slog.String("component", "streamarchive"),
			slog.String("error", fmt.Sprintf("%+v", err)))
		utils.RespondWithError(w, 400, "Issue building boundary acceptable path to file", err, a.Logger)
		return
	}
	fi, err := a.RootFileHandler.Stat(fullPath)
	if err != nil {
		a.Logger.Error("error reading file",
			slog.String("component", "streamarchive"),
			slog.String("error", fmt.Sprintf("%+v", err)))
		dir := filepath.Dir(fullPath)
		//dirStat, err := os.Stat(dir)
		if dirStat, err := a.RootFileHandler.Stat(dir); dirStat.IsDir() && err == nil {
			a.Logger.Debug("looking for closest match",
				slog.String("component", "streamarchive"))
			fileToMatch := filepath.Base(fullPath)
			closestMatch, err := utils.FindClosestMatch(dir, fileToMatch)
			a.Logger.Debug(fmt.Sprintf("matched %s to %s.\n", fileToMatch, closestMatch),
				slog.String("component", "streamarchive"))
			if err != nil {
				a.Logger.Error("error finding matching files",
					slog.String("component", "streamarchive"),
					slog.String("error", fmt.Sprintf("%+v", err)))
				utils.RespondWithError(w, 400, "Couldn't reach file or directory.", err, a.Logger)
				return
			}
			fullPath = closestMatch
		} else {
			a.Logger.Error("error reading file or invalid path",
				slog.String("component", "streamarchive"),
				slog.String("error", fmt.Sprintf("%+v", err)))
			utils.RespondWithError(w, 400, "Couldn't reach file or directory.", err, a.Logger)
			return
		}
	}
	fi, err = a.RootFileHandler.Stat(fullPath)
	//fi, err = os.Stat(fullPath)
	if fi != nil && fi.IsDir() {
		utils.RespondWithError(w, 400, "Can't stream a directory", err, a.Logger)
		return
	}
	//file, err := os.Open(fullPath)
	file, err := a.RootFileHandler.Open(fullPath)
	if err != nil {
		a.Logger.Error("error reading file or invalid path",
			slog.String("component", "streamarchive"),
			slog.String("error", fmt.Sprintf("%+v", err)))
		utils.RespondWithError(w, 500, "Couldn't reach file or directory.", err, a.Logger)
		return
	}
	w.Header().Set("Cache-Control", "no-cache")
	fullPath, err = filepath.Abs(filepath.Join(a.RootFileHandler.Name(), fullPath))
	if err != nil {
		a.Logger.Error("error forming filepath within acceptable directory bounds",
			slog.String("component", "streamarchive"),
			slog.String("error", fmt.Sprintf("%+v", err)))
		utils.RespondWithError(w, 500, "Couldn't reach file or directory.", err, a.Logger)
		return
	}
	err, contentType := streamZipImages(fullPath, w, requestedPage, a.Logger)
	if err != nil {
		utils.RespondWithError(w, 500, "Error opening file.", err, a.Logger)
		return
	}
	defer file.Close()
	/*contentType, err := readContentType(file)
	if err != nil {
		log.Println(err)
		utils.RespondWithError(w, 500, "Internal error.", err)
		return
	}*/
	a.Logger.Debug(fmt.Sprintf("serving filetype %s", contentType),
		slog.String("component", "streamarchive"))
	//w.Header().Set("Content-Type", contentType)
	//http.ServeContent(w, r, file.Name(), fi.ModTime(), file) Ready method.
}

func streamZipImages(archivePath string, w http.ResponseWriter, requestedPage int, logger *slog.Logger) (error, string) {
	logger.Debug("streaming zip images", slog.String("component", "streamzipimages"),
		slog.Group("variables",
			slog.String("path", fmt.Sprintf("%s", archivePath)),
		))
	cache := []*zip.File{}
	contentType := ""
	reader, err := zip.OpenReader(archivePath)
	if err != nil {
		return err, ""
	}
	defer reader.Close()
	for _, f := range reader.File {
		cache = append(cache, f)
	}
	//Assume the call for 1st page is '1' -> 0th index of the cache.
	requestedPage -= 1
	finalPage := len(cache) - 1

	//Check limits.
	logger.Info(fmt.Sprintf("received a request for page #%d to be displayed", requestedPage),
		slog.String("component", "streamzipimages"))
	if requestedPage > finalPage {
		overflow := (requestedPage - finalPage)
		requestedPage = overflow
	}
	if requestedPage < 0 {
		overflow := math.Abs(float64(requestedPage))
		requestedPage = (finalPage - int(overflow))
	}
	if requestedPage < len(cache) {
		logger.Info(fmt.Sprintf("serving page #%d", requestedPage),
			slog.String("component", "streamzipimages"))
		imageReader, err := cache[requestedPage].Open()
		if err != nil {
			return err, ""
		}

		buf := make([]byte, 512)
		n, err := imageReader.Read(buf)
		contentType = http.DetectContentType(buf[:n])
		if err != nil && err != io.EOF {
			return err, ""
		}
		imageReader, _ = cache[requestedPage].Open()
		w.Header().Set("Content-Type", contentType)
		w.WriteHeader(http.StatusOK)
		if err != nil {
			return err, ""
		}

		_, err = io.Copy(w, imageReader)
		if err != nil {
			return err, ""
		}
	}
	return nil, contentType
}
