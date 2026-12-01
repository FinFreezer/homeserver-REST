package handlers

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net/http"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/finfreezer/homeserver/cmd/server/functionality/utils"
)

type FileNode struct {
	Name     string     `json:"name"`
	IsDir    bool       `json:"isDir"`
	Children []FileNode `json:"children,omitempty"`
}

type fileMatch struct {
	Score float64
	File  fs.DirEntry
	Path  string
}

type FileGroup map[string][]os.DirEntry

// GET /api/search/{term...}
func (a *ApiConfig) SearchMedia(w http.ResponseWriter, r *http.Request) {
	type SearchResult struct {
		Name string `json:"name"`
		Path string `json:"path"`
	}
	type response struct {
		Results []SearchResult `json:"results"`
	}
	searchTerm := r.PathValue("term")
	matchSlice, err := searchForMatches(a.AssetRoot, searchTerm, a.Logger)
	if err != nil {
		a.Logger.Error("responding with error",
			slog.String("error", fmt.Sprintf("%+v", err)))
		utils.RespondWithError(w, 204, err.Error(), err, a.Logger)
		return
	}
	responseSlice := []SearchResult{}
	for _, match := range matchSlice {
		newResult := SearchResult{
			Name: match.File.Name(),
			Path: match.Path,
		}
		responseSlice = append(responseSlice, newResult)
	}
	a.Logger.Info("successfully found match(es)",
		slog.String("component", "searchmedia"))
	utils.RespondWithJSON(w, 200, responseSlice, a.Logger)
}

// GET /api/dir/{path...}
func (a *ApiConfig) ListContents(w http.ResponseWriter, r *http.Request) {
	var dirOnly bool
	type FileInfo struct {
		Name  string `json:"name"`
		IsDir bool   `json:"isDir"`
	}
	type ListDirResponse struct {
		Message string   `json:"reply"`
		Files   FileNode `json:"directory"`
	}
	fullPath := a.CurrentRoot + r.PathValue("path")
	dirOnlyFlag := r.URL.Query().Get("dirOnly")
	listDepthStr := r.URL.Query().Get("recDepth")
	listDepthInt, err := strconv.Atoi(listDepthStr)
	if err != nil {
		a.Logger.Error("invalid conversion from string to integer",
			slog.String("component", "listcontents"),
			slog.String("error", fmt.Sprintf("%+v", err)))
		listDepthInt = 0
	}
	if dirOnlyFlag == "true" {
		dirOnly = true
	} else {
		dirOnly = false
	}
	a.Logger.Debug(fmt.Sprintf("received a request to list contents at %s + %s with dirOnly value of %v and depth of %d",
		a.CurrentRoot, r.PathValue("path"), dirOnly, listDepthInt))
	//fi, err := os.Stat(fullPath)
	fullPath, err = a.getRootPath(fullPath)
	if err != nil {
		a.Logger.Error("error forming path within accepted bounds",
			slog.String("component", "listcontents"),
			slog.Group("variables", slog.String("path", fullPath)),
			slog.String("error", fmt.Sprintf("%+v", err)))
		utils.RespondWithError(w, 400, "Issue finding directory", err, a.Logger)
		return
	}
	fi, err := a.RootFileHandler.Stat(fullPath)
	if err != nil || !fi.IsDir() {
		a.Logger.Error("unable to read directory",
			slog.String("component", "listcontents"),
			slog.Group("variables", slog.String("path", fullPath)),
			slog.String("error", fmt.Sprintf("%+v", err)))
		utils.RespondWithError(w, 400, "Issue finding directory", err, a.Logger)
		return
	}
	resultTree, err := buildFileTree(fullPath, dirOnly, listDepthInt, a.Logger, a.RootFileHandler)
	if err != nil {
		a.Logger.Error("failed to build internal file tree",
			slog.String("component", "listcontents"),
			slog.String("error", fmt.Sprintf("%+v", err)))
		utils.RespondWithError(w, 500, "Issue building directory tree-view", err, a.Logger)
		return
	}
	a.Logger.Info(fmt.Sprintf("successfully served a request to list files in %s", fullPath),
		slog.String("component", "listcontents"))
	msg := fmt.Sprintf("Listing files in %s", fullPath)
	utils.RespondWithJSON(w, http.StatusOK,
		ListDirResponse{
			Message: msg,
			Files:   resultTree,
		}, a.Logger,
	)
}

// PUT /dev/cd
func (a *ApiConfig) MoveRootDirectory(w http.ResponseWriter, r *http.Request) {
	defer r.Body.Close()
	type response struct {
		Message string `json:"reply"`
	}
	type Request struct {
		NewDirectory string `json:"newDir"`
	}
	reqData := Request{}
	dec := json.NewDecoder(r.Body)
	if err := dec.Decode(&reqData); err != nil {
		a.Logger.Error("error decoding request",
			slog.String("component", "moverootdirectory"),
			slog.String("error", fmt.Sprintf("%+v", err)))
		utils.RespondWithError(w, 500, "Decoder error", err, a.Logger)
		return
	}
	reqData.NewDirectory = strings.ReplaceAll(reqData.NewDirectory, "%20", " ")
	newRoot := filepath.Join(a.CurrentRoot, reqData.NewDirectory)
	newRoot = filepath.Clean(newRoot) + string(filepath.Separator)
	absRoot, err := filepath.Abs(a.AssetRoot)
	if err != nil {
		utils.RespondWithError(w, 500, "Error resolving asset root", err, a.Logger)
		return
	}
	absNewPath, err := filepath.Abs(newRoot)
	if err != nil {
		utils.RespondWithError(w, 500, "Error resolving new path.", err, a.Logger)
		return
	}
	if !strings.HasPrefix(absNewPath+string(filepath.Separator), absRoot+string(filepath.Separator)) {
		a.Logger.Error(fmt.Sprintf("trying to reach out of bounds path, '%s' is not within allowed bounds of '%s'", absNewPath, absRoot),
			slog.String("component", "moverootdirectory"))
		utils.RespondWithError(w, 403, "New root out of allowed bounds.", err, a.Logger)
		return
	}
	a.Logger.Debug(fmt.Sprintf("received a request to move root to '%s'", newRoot),
		slog.String("component", "moverootdirectory"))
	//fi, err := os.Stat(newRoot)
	fi, err := a.RootFileHandler.Stat(newRoot)
	if err != nil {
		dir := filepath.Dir(filepath.Clean(newRoot))
		dirToFind := filepath.Base(newRoot)
		a.Logger.Debug(fmt.Sprintf("finding optional matches for path %s.\n", dir),
			slog.String("component", "moverootdirectory"))
		closestMatch, err := utils.FindClosestMatch(dir, dirToFind)
		if err != nil {
			utils.RespondWithError(w, 400, "Error finding new root.", err, a.Logger)
			return
		} else {
			a.Logger.Debug(fmt.Sprintf("matched %s to %s.\n", dirToFind, closestMatch),
				slog.String("component", "moverootdirectory"))
			newRoot = closestMatch
		}
	}
	//fi, err = os.Stat(newRoot)
	fi, err = a.RootFileHandler.Stat(newRoot)
	if fi != nil && !fi.IsDir() {
		utils.RespondWithError(w, 400, "New root must be a directory.", nil, a.Logger)
		return
	}
	a.CurrentRoot = newRoot
	a.Logger.Info(fmt.Sprintf("successfully served a request to move root to %s", newRoot))
	utils.RespondWithJSON(w, 200, response{
		Message: "Root moved successfully.",
	}, a.Logger)
}

// POST /dev/remoteUpdate
func (a *ApiConfig) UpdateAndRestart(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		utils.RespondWithError(w, http.StatusMethodNotAllowed, "Access forbidden", nil, a.Logger)
		return
	}
	type response struct {
		Message string `json:"reply"`
	}
	logsDir := "./logs"
	if err := os.MkdirAll(logsDir, 0750); err != nil {
		utils.RespondWithError(w, http.StatusInternalServerError, "Cannot create logs directory", err, a.Logger)
		return
	}
	utils.RespondWithJSON(w, 200, response{
		Message: "Executing server restart.",
	}, a.Logger)
	if flusher, ok := w.(http.Flusher); ok {
		flusher.Flush()
	}

	go func() {
		time.Sleep(100 * time.Millisecond)

		// Execute update completely detached
		if err := runUpdateDetached(); err != nil {
			a.Logger.Error("update failed",
				slog.String("component", "updateandrestart"),
				slog.String("error", fmt.Sprintf("%+v", err)))
		}
	}()

	go func() {
		time.Sleep(2 * time.Second)
		a.Logger.Info("server shutting down for an update")
		os.Exit(0)
	}()
}

func runUpdateDetached() error {
	h, m, s := time.Now().Clock()
	logFileName := fmt.Sprintf("./logs/%02d-%02d-%02d-update.log", h, m, s)
	cmd := exec.Command("bash", "-c", "nohup ./localupdate.sh > "+logFileName+" 2>&1 &")
	//cmd := exec.Command("bash", "-c", "nohup ./localupdate.sh > update.log 2>&1 &")
	cmd.Dir = "."

	if err := cmd.Start(); err != nil {
		return fmt.Errorf("failed to start: %v", err)
	}

	if err := cmd.Process.Release(); err != nil {
		return fmt.Errorf("failed to release: %v", err)
	}

	return nil
}

func buildFileTree(fromPath string, dirOnly bool, depth int, logger *slog.Logger, root *os.Root) (FileNode, error) {
	logger.Debug(fmt.Sprintf("Building filetree from path %s", fromPath))
	fullPath, err := filepath.Abs(filepath.Join(root.Name(), fromPath))
	itemList, err := os.ReadDir(fullPath)
	if err != nil {
		return FileNode{}, err
	}
	//itemList = sortFilesByNumber(itemList)
	itemList = doubleSort(itemList, logger)
	info, err := root.Stat(fromPath)
	//info, err := os.Stat(fromPath)
	if err != nil || !info.IsDir() {
		return FileNode{Name: info.Name(), IsDir: false}, err
	}
	currentDir := FileNode{Name: info.Name(), IsDir: true, Children: []FileNode{}}
	if dirOnly {
		for _, item := range itemList {
			if item.IsDir() {
				childNode := FileNode{}
				err = nil
				if depth > 0 {
					childNode, err = buildFileTree(path.Join(fromPath, item.Name()), dirOnly, depth-1, logger, root)
				} else {
					childNode.Name = item.Name()
					childNode.IsDir = item.IsDir()
					childNode.Children = nil
				}
				currentDir.Children = append(currentDir.Children, childNode)
				if err != nil {
					return childNode, err
				}
			}
		}
		return currentDir, nil

	} else {
		for _, item := range itemList {
			if !item.IsDir() {
				currentDir.Children = append(currentDir.Children,
					FileNode{
						Name:  item.Name(),
						IsDir: item.IsDir(),
					})

			} else {
				childNode := FileNode{}
				err = nil
				if depth > 0 {
					childNode, err = buildFileTree(path.Join(fromPath, item.Name()),
						dirOnly,
						depth-1,
						logger,
						root)
				} else {
					childNode.Name = item.Name()
					childNode.IsDir = item.IsDir()
					childNode.Children = nil
				}
				if err != nil {
					return childNode, err
				}
				currentDir.Children = append(currentDir.Children, childNode)
			}
		}
		return currentDir, nil
	}

}

func doubleSort(files []os.DirEntry, logger *slog.Logger) []os.DirEntry {
	groupMap := groupFilesByFirstChar(files)
	keySlice := []string{}
	overallFileSlice := []os.DirEntry{}
	for key := range groupMap {
		keySlice = append(keySlice, key)
	}
	sort.Strings(keySlice)

	for _, key := range keySlice {
		overallFileSlice = append(overallFileSlice, utils.SortFilesByNumber(groupMap[key], logger)...)
	}
	return overallFileSlice
}

func groupFilesByFirstChar(files []os.DirEntry) map[string][]os.DirEntry {
	groupMap := make(map[string][]os.DirEntry)
	for _, file := range files {
		firstLetter := strings.ToLower(string(file.Name()[0]))
		if _, ok := groupMap[firstLetter]; !ok {
			groupMap[firstLetter] = []os.DirEntry{file}
		} else {
			groupMap[firstLetter] = append(groupMap[firstLetter], file)
		}
	}
	return groupMap
}

func searchForMatches(root string, searchTerm string, logger *slog.Logger) ([]fileMatch, error) {
	logger.Debug(fmt.Sprintf("Starting search from  %s", root),
		slog.String("component", "searchformatches"))
	matchDict := make(map[string]fileMatch)
	scoreDict := make(map[float64][]string)
	finalMatches := []fileMatch{}
	walkErr := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if !d.IsDir() {
			name := strings.ToLower(d.Name())
			term := strings.ToLower(searchTerm)
			if strings.Contains(name, term) {
				score := calculateMatchScore(d.Name(), searchTerm, logger)
				matchDict[d.Name()] = fileMatch{
					Score: score,
					File:  d,
					Path:  path,
				}
				scoreDict[score] = append(scoreDict[score], d.Name())
			}
		}
		return nil
	})
	if walkErr != nil {
		logger.Error("error during WalkDir",
			slog.String("component", "searchformatches"),
			slog.String("error", fmt.Sprintf("%+v", walkErr)))
	}
	valueSlice := []float64{}
	for _, fileMatch := range matchDict {
		valueSlice = append(valueSlice, fileMatch.Score)
	}
	sort.Float64s(valueSlice)
	slices.Reverse(valueSlice)
	valueSlice = slices.Compact(valueSlice)
	for _, value := range valueSlice {
		matches := scoreDict[value]
		for _, match := range matches {
			fileMatch := matchDict[match]
			finalMatches = append(finalMatches, fileMatch)
			if len(finalMatches) > 9 {
				break
			}
		}
		if len(finalMatches) > 9 {
			break
		}
	}
	if len(finalMatches) < 1 {
		return finalMatches, errors.New("No matches found.")
	}
	return finalMatches, nil
}

func calculateMatchScore(name string, searchTerm string, logger *slog.Logger) float64 {
	standardizedName := strings.ToLower(name)
	standardizedTerm := strings.ToLower(searchTerm)
	var totalScore float64 = 0.0
	if strings.Contains(standardizedName, standardizedTerm) {
		totalScore = 1.0 + (float64(len(standardizedTerm)) / float64(len(standardizedName)))
		/*if totalScore > 1.0 {
			totalScore = 1.0
		}*/
		return totalScore
	}
	fullParts := strings.Split(standardizedTerm, " ")
	maxPartialScore := 1.0 / float64(len(fullParts))
	logger.Debug(fmt.Sprintf("Max partial score of %.2f", maxPartialScore),
		slog.String("component", "calculatematchscore"))
	for _, part := range fullParts {
		if strings.Contains(standardizedName, part) {
			//adjustmentFactor := calcLengthAdjustment(standardizedName, part)
			totalScore += maxPartialScore * 0.8 //Adjust for only including partial terms separately.
		} else {
			for i := len(part) - 1; i > 0; i-- {
				if len(part[:i]) < 3 {
					totalScore += 0.0
					break
				}
				logger.Debug(fmt.Sprintf("Comparing %s to %s", part[:i], standardizedName),
					slog.String("component", "calculatematchscore"))
				if strings.Contains(standardizedName, part[:i]) {
					adjustmentFactor := calcLengthAdjustment(standardizedName, part[:i], part)
					totalScore += maxPartialScore * adjustmentFactor
					logger.Debug(fmt.Sprintf("Scoring term %s in %s as %.2f", standardizedName, part[:i], totalScore),
						slog.String("component", "calculatematchscore"))
					break
				}
			}
		}
	}
	return totalScore
}

func calcLengthAdjustment(original string, part string, fullPart string) float64 {
	start := strings.Index(original, part)
	matchingPart := original[start:]
	end := strings.Index(matchingPart, " ")
	if end == -1 {
		end = len(matchingPart) - 1
	}
	comparisonSlice := matchingPart[:end]
	partLengthFactor := float64(len(part)) / float64(len(fullPart))
	adjustmentFactor := (float64(len(part)) / float64(len(comparisonSlice))) * partLengthFactor
	return adjustmentFactor
}
