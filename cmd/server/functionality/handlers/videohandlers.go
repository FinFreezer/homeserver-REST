package handlers

import (
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/finfreezer/homeserver/cmd/server/functionality/utils"
)

// GET /api/stream/{path...}
func (a *ApiConfig) StreamVideo(w http.ResponseWriter, r *http.Request) {
	type Response struct {
		Message string `json:"reply"`
	}
	requestPath := r.PathValue("path")
	var fullPath string
	//fullPath := filepath.Join(a.CurrentRoot, r.PathValue("path"))
	if strings.Contains(requestPath, a.CurrentRoot) {
		fullPath = r.PathValue("path")
	} else {
		fullPath = filepath.Join(a.CurrentRoot, r.PathValue("path"))
	}
	a.Logger.Debug(fmt.Sprintf("received a request to stream path %s", fullPath),
		slog.String("component", "streamvideo"))
	//fi, err := os.Stat(fullPath)
	fullPath, err := a.getRootPath(fullPath)
	if err != nil {
		a.Logger.Error("error building boundary acceptable path to file",
			slog.String("component", "streamvideo"),
			slog.String("error", fmt.Sprintf("%+v", err)))
		utils.RespondWithError(w, 400, "Issue finding directory", err, a.Logger)
		return
	}
	fi, err := a.RootFileHandler.Stat(fullPath)
	if err != nil {
		dir := filepath.Dir(fullPath)
		//dirStat, err := os.Stat(dir)
		if dirStat, err := a.RootFileHandler.Stat(dir); dirStat.IsDir() && err == nil {
			a.Logger.Debug("looking for closest match",
				slog.String("component", "streamvideo"))
			fileToMatch := filepath.Base(fullPath)
			closestMatch, err := utils.FindClosestMatch(dir, fileToMatch)
			a.Logger.Debug(fmt.Sprintf("matched %s to %s", fileToMatch, closestMatch))
			if err != nil {
				a.Logger.Error("error finding match",
					slog.String("component", "streamvideo"),
					slog.String("error", fmt.Sprintf("%+v", err)))
				utils.RespondWithError(w, 400, "Couldn't reach file or directory.\n", err, a.Logger)
				return
			}
			fullPath = closestMatch
		} else {
			a.Logger.Error("error reading path or invalid target",
				slog.String("component", "streamvideo"),
				slog.String("error", fmt.Sprintf("%+v", err)))
			utils.RespondWithError(w, 400, "Couldn't reach file or directory.\n", err, a.Logger)
			return
		}
	}
	//fi, err = os.Stat(fullPath)
	fi, err = a.RootFileHandler.Stat(fullPath)
	if fi != nil && fi.IsDir() {
		utils.RespondWithError(w, 400, "Can't stream a directory.\n", err, a.Logger)
		return
	}
	if sendPlaylist := r.URL.Query().Get("playlist"); sendPlaylist == "only" {
		utils.RespondWithJSON(w, 200,
			Response{
				Message: strings.ReplaceAll(r.URL.String(), "playlist=only", "playlist=true")}, a.Logger,
		)
		return
	}
	if sendPlaylist := r.URL.Query().Get("playlist"); sendPlaylist == "true" {
		servePlaylist(w, fullPath, a.CurrentRoot, a.Logger, a.RootFileHandler)
		return
	}
	//file, err := os.Open(fullPath)
	file, err := a.RootFileHandler.Open(fullPath)
	if err != nil {
		utils.RespondWithError(w, 500, "Error opening file.\n", err, a.Logger)
		return
	}
	defer file.Close()
	contentType, err := utils.ReadContentType(file)
	if err != nil {
		a.Logger.Error("error determining content type",
			slog.String("component", "streamvideo"),
			slog.String("error", fmt.Sprintf("%+v", err)))
		utils.RespondWithError(w, 500, "Internal error.", err, a.Logger)
		return
	}
	a.Logger.Debug(fmt.Sprintf("serving filetype %s", contentType),
		slog.String("component", "streamvideo"))
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("Accept-Ranges", "bytes")
	//http.ServeContent(w, r, file.Name(), fi.ModTime(), file) Ready method.
	rangeHeader := r.Header.Get("Range")
	if rangeHeader != "" {
		err, code := readByteRange(file, rangeHeader, w, a.Logger)
		if err != nil && err != io.EOF && code != 0 {
			utils.RespondWithError(w, code, "Problem streaming file.", err, a.Logger)
			a.Logger.Error("error reading file byterange",
				slog.String("component", "streamvideo"),
				slog.String("error", fmt.Sprintf("%+v", err)))
			return
		} else {
			return
		}

	} else {
		w.WriteHeader(200)
		a.Logger.Info("successfully serving full-file streaming request")
		maxBytesPerWrite := 5 << 20
		//maxBytesPerWrite := 5 << 10
		writeData := make([]byte, maxBytesPerWrite)
		var offsetN int64 = 0

		for {
			nFile, err := file.ReadAt(writeData, offsetN)
			if nFile == 0 {
				// #nosec G705 Writes only trusted data from backend
				_, err = w.Write(writeData)
				if err != nil {
					a.Logger.Error("error writing data to response",
						slog.String("component", "streamvideo"),
						slog.String("error", fmt.Sprintf("%+v", err)))
					return
				}
				if flusher, ok := w.(http.Flusher); ok {
					flusher.Flush()
				}
				return
			}
			offsetN += int64(nFile)
			//_, err = io.Copy(writeBuffer, file)
			// #nosec G705 Writes only trusted data from backend
			_, err = w.Write(writeData[:nFile])
			if err != nil {
				a.Logger.Error("error writing data to response",
					slog.String("component", "streamvideo"),
					slog.String("error", fmt.Sprintf("%+v", err)))
				return
			}
		}
	}
}

func readByteRange(file *os.File, byteRange string, w http.ResponseWriter, logger *slog.Logger) (error, int) {
	fileInfo, err := file.Stat()
	fileSize := fileInfo.Size()
	if err != nil {
		return errors.New("Error getting fileinfo."), 500
	}

	if !strings.HasPrefix(byteRange, "bytes=") {
		return errors.New("No range found or corrupted header."), 416
	}
	trimmedByteRange := strings.TrimPrefix(byteRange, "bytes=")
	if start, end, found := strings.Cut(trimmedByteRange, "-"); !found {
		return errors.New("No range found or corrupted header."), 416

	} else {

		maxBytesPerWrite := 5 << 20
		writeData := make([]byte, maxBytesPerWrite)
		startInt, err := strconv.Atoi(start)
		if err != nil {
			logger.Error("error converting byte range",
				slog.String("starting bytes", start),
				slog.String("component", "readbyterange"),
			)
			return errors.New("Error converting range."), 416
		}

		if end == "" && startInt < int(fileSize) {
			w.Header().Set("Content-Length", strconv.Itoa(int(fileSize-int64(startInt)+1)))
			w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", startInt, fileSize-1, fileSize))
			logger.Info("streaming full request with status 200",
				slog.String("component", "readbyterange"))
			w.WriteHeader(206)
			for n := startInt; n < int(fileSize); {
				nRead, err := file.ReadAt(writeData, int64(startInt))
				if nRead == 0 {
					if flusher, ok := w.(http.Flusher); ok {
						flusher.Flush()
					}
					return nil, 0
				}
				startInt += nRead
				if err != nil && err != io.EOF {
					return err, 0
				}
				// #nosec G705 Writes only trusted data from backend
				_, err = w.Write(writeData[:nRead])
				if err != nil {
					if flusher, ok := w.(http.Flusher); ok {
						flusher.Flush()
					}
					return nil, 0
				}
			}
			if flusher, ok := w.(http.Flusher); ok {
				flusher.Flush()
			}
			return err, 0
		} else {
			endInt, err := strconv.Atoi(end)
			if err != nil {
				logger.Error("error converting byte range",
					slog.String("starting bytes", end),
					slog.String("component", "readbyterange"),
				)
				return errors.New("Error converting range."), 416
			}
			if startInt < endInt && endInt < int(fileSize) {
				w.Header().Set("Content-Length", strconv.Itoa(int(endInt-startInt+1)))
				w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", startInt, endInt, fileSize))
				logger.Info("streaming byte range request with status 206",
					slog.String("component", "readbyterange"))
				w.WriteHeader(206)
				for n := startInt; n < endInt; {
					if endInt-n < len(writeData) {
						writeData = make([]byte, endInt-n-1)
					}
					//file.Seek(int64(startInt), 0)
					nRead, err := file.ReadAt(writeData, int64(n))
					if nRead == 0 {
						if flusher, ok := w.(http.Flusher); ok {
							flusher.Flush()
						}
						return nil, 0
					}
					n += nRead
					if err != nil && err != io.EOF {
						return err, 500
					}
					// #nosec G705 Writes only trusted data from backend
					_, err = w.Write(writeData[:nRead])
					if err != nil {
						if flusher, ok := w.(http.Flusher); ok {
							flusher.Flush()
						}
						return nil, 0
					}
				}
				return err, 200
			} else {
				return errors.New("Invalid byte range."), 416
			}
		}
	}
}

func createDefaultPlaylist(path, currentRoot string, logger *slog.Logger, root *os.Root) *os.File {
	logger.Debug(fmt.Sprintf("Creating a playlist with current directory for %s", path),
		slog.String("component", "createdefaultplaylist"))
	streamingPath := os.Getenv("DST_SERVER") + os.Getenv("DFLT_PORT") + "/stream/"
	startFrom := filepath.Base(path)
	logger.Debug(fmt.Sprintf("Start from episode '%s'", startFrom),
		slog.String("component", "createDefaultPlaylist"))
	dir := filepath.Dir(path)
	//dirStat, err := os.Stat(dir)
	dirStat, err := root.Stat(dir)
	if err != nil {
		logger.Error("problem getting dirStat",
			slog.String("component", "createdefaultplaylist"),
			slog.String("error", fmt.Sprintf("%+v", err)),
		)
		return nil
	}
	if _, err := root.Stat(dir + "/playlist.m3u"); !errors.Is(err, os.ErrNotExist) {
		err = root.Remove(dir + "/playlist.m3u")
		if err != nil {
			logger.Error("error removing playlist file",
				slog.String("component", "createdefaultplaylist"),
				slog.String("error", fmt.Sprintf("%+v", err)),
			)
		}
	}
	/*if _, err := os.Stat(dir + "/playlist.m3u"); !errors.Is(err, os.ErrNotExist) {
		os.Remove(dir + "/playlist.m3u")
	}*/
	playlist, err := root.Create(dir + "/playlist.m3u")
	//playlist, err := os.Create(dir + "/playlist.m3u")
	if err != nil {
		logger.Error("problem creating file",
			slog.String("component", "createdefaultplaylist"),
			slog.String("error", fmt.Sprintf("%+v", err)),
		)
		return nil
	}
	_, err = playlist.Write([]byte("#EXTM3U\n"))
	if err != nil {
		logger.Error("error writing file header data to upstream",
			slog.String("component", "createdefaultplaylist"),
			slog.String("error", fmt.Sprintf("%+v", err)),
		)
	}
	_, err = playlist.Write([]byte("#PLAYLIST: Streaming\n"))
	if err != nil {
		logger.Error("error writing file header data to upstream",
			slog.String("component", "createdefaultplaylist"),
			slog.String("error", fmt.Sprintf("%+v", err)),
		)
	}
	if dirStat.IsDir() {
		entryList, err := os.ReadDir(dir)
		if err != nil {
			logger.Error("problem reading directory",
				slog.String("component", "createdefaultplaylist"),
				slog.String("error", fmt.Sprintf("%+v", err)),
			)
			return nil
		}
		mediaEntryList := []os.DirEntry{}
		for _, entry := range entryList {
			if isValidType(entry.Name()) {
				mediaEntryList = append(mediaEntryList, entry)
			}
		}
		mediaEntryList = utils.SortFilesByNumber(mediaEntryList, logger)
		mediaEntryList, episode := moveEpisodeToStart(mediaEntryList, startFrom)
		lastEp := len(mediaEntryList)
		for _, entry := range mediaEntryList {
			if episode > lastEp {
				episode = 1
			}
			infoStr := fmt.Sprintf("Episode %d", episode)
			urlPath, err := url.Parse(streamingPath + (cleanPath(dir+"/"+entry.Name(), currentRoot, logger)))
			if err != nil {
				logger.Error("error parsing url path",
					slog.String("component", "createdefaultplaylist"),
					slog.String("error", fmt.Sprintf("%+v", err)),
				)
				return nil
			}
			if !entry.IsDir() {
				toWrite := fmt.Sprintf("#EXTINF:-1,%s\n%s\n",
					infoStr, urlPath.String(),
				)
				_, writeErr := playlist.Write([]byte(toWrite))
				if writeErr != nil {
					logger.Error("error writing data to upstream",
						slog.String("component", "createdefaultplaylist"),
						slog.String("error", fmt.Sprintf("%+v", err)),
					)
				}
				episode += 1
			}
		}
		_, seekErr := playlist.Seek(0, 0)
		if seekErr != nil {
			logger.Error("error setting file offset",
				slog.String("component", "createdefaultplaylist"),
				slog.String("error", fmt.Sprintf("%+v", err)),
			)
		}
		return playlist
	} else {
		return nil
	}
}

func servePlaylist(w http.ResponseWriter, fullPath, currentRoot string, logger *slog.Logger, rootFileHandler *os.Root) {
	//fi, err := os.Stat(fullPath)
	fi, err := rootFileHandler.Stat(fullPath)
	if err != nil {
		logger.Error("error reading path",
			slog.String("component", "serveplaylist"),
			slog.String("error", fmt.Sprintf("%+v", err)))
		utils.RespondWithError(w, 400, "Couldn't reach target.\n", err, logger)
		return
	}
	if fi.IsDir() {
		utils.RespondWithError(w, 400, "Can't stream a directory.\n", err, logger)
		return
	}
	if playlist := createDefaultPlaylist(fullPath, currentRoot, logger, rootFileHandler); playlist != nil {
		defer playlist.Close()
		logger.Info("responding with a playlist",
			slog.String("component", "serveplaylist"))
		w.Header().Set("Content-Type", "audio/x-mpegurl")
		w.Header().Set("Content-Disposition", "inline; filename=\"playlist.m3u\"")
		w.WriteHeader(200)
		_, copyErr := io.Copy(w, playlist)
		if copyErr != nil {
			logger.Error("error copying data to upstream",
				slog.String("component", "serveplaylist"),
				slog.String("error", fmt.Sprintf("%+v", copyErr)))
		}
		return
	}
	utils.RespondWithError(w, 400, "Unable to reach target.", err, logger)
}

func isValidType(name string) bool {
	validTypes := []string{".mp3", ".mp4", ".mkv", ".wav", ".avi", ".webm"}
	for _, typeName := range validTypes {
		if strings.Contains(name, typeName) {
			return true
		}
	}
	return false
}

func moveEpisodeToStart(files []os.DirEntry, firstEp string) ([]os.DirEntry, int) {
	firstIdx := 0
	newFiles := []os.DirEntry{}
	for i, file := range files {
		if strings.Contains(file.Name(), firstEp) {
			firstIdx = i
		}
	}
	newFiles = append(newFiles, files[firstIdx:]...)
	newFiles = append(newFiles, files[:firstIdx]...)
	return newFiles, firstIdx + 1
}

func cleanPath(internal string, currentRoot string, logger *slog.Logger) string {
	logger.Debug(fmt.Sprintf("Working with internal path of %s, and root of %s.", internal, currentRoot),
		slog.String("component", "cleanPath"))
	pathList := strings.Split(internal, "/")
	rootList := strings.Split(currentRoot, "/")
	rootList[0] = "stream"
	pathList[0] = "stream"
	relativeRoot := path.Join(rootList...) + "/"
	newPath := path.Join(pathList...)
	logger.Debug(fmt.Sprintf("Moving %s to match %s", newPath, relativeRoot),
		slog.String("component", "cleanPath"))
	pathToReturn := strings.ReplaceAll(newPath, relativeRoot, "")
	return pathToReturn
}
