package utils

import (
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/finfreezer/homeserver/internal/database"
)

func ReadContentType(f *os.File) (string, error) {
	readBuffer := make([]byte, 512)
	n, err := f.Read(readBuffer)
	_, seekErr := f.Seek(0, 0)
	if seekErr != nil {
		return "", seekErr
	}
	if err != nil && err != io.EOF && n != 0 {
		return "", err
	}
	return http.DetectContentType(readBuffer), nil
}

func SortFilesByNumber(files []os.DirEntry, logger *slog.Logger) []os.DirEntry {
	//log.Println("Sorting files..")
	fileMap := make(map[int]os.DirEntry)
	fileNumbers := []int{}
	unNumberedFiles := []os.DirEntry{}
	for _, file := range files {
		fileNumber, err := findFileNumber(file.Name())
		if err != nil {
			logger.Error("error sorting files",
				slog.String("component", "sortfilesbynumber"),
				slog.String("error", fmt.Sprintf("%+v", err)))
			return files
		}
		if fileNumber == -1 {
			unNumberedFiles = append(unNumberedFiles, file)
		} else {
			if _, ok := fileMap[fileNumber]; !ok {
				fileMap[fileNumber] = file
			} else {
				for i := range 999 {
					fileNumber += i
					if _, ok := fileMap[fileNumber]; !ok {
						fileMap[fileNumber] = file
						break
					}
				}

			}
			fileNumbers = append(fileNumbers, fileNumber)
		}
	}
	return append(sortFileSlice(fileMap, fileNumbers), unNumberedFiles...)
}

func findFileNumber(filename string) (int, error) {
	//log.Println("Reading file numbers...")
	numberStart := -1
	numberEnd := -1
	for i, char := range filename {
		if unicode.IsNumber(char) {
			numberStart = i
			break
		}
	}
	if numberStart != -1 {
		for i, char := range filename[numberStart:] {
			if !unicode.IsNumber(char) {
				numberEnd = numberStart + i
				break
			}
		}
	}

	if numberStart == -1 || numberEnd == -1 {
		return -1, nil
	}
	//log.Printf("Number '%s' found for file %s.\n", filename[numberStart:numberEnd], filename)
	return strconv.Atoi(filename[numberStart:numberEnd])
}

func sortFileSlice(filemap map[int]os.DirEntry, fileslice []int) []os.DirEntry {
	//log.Println("Sorting slice indexes...")
	sort.Ints(fileslice)
	sortedFiles := make([]os.DirEntry, len(fileslice))
	for i, fileNumber := range fileslice {
		//log.Printf("Sorting %s to place %d.", filemap[fileNumber].Name(), i)
		sortedFiles[i] = filemap[fileNumber]
	}
	return sortedFiles
}

func FindClosestMatch(dirPath, fileToMatch string) (string, error) {
	files, err := os.ReadDir(dirPath)
	if err != nil {
		return "", err
	}
	for _, file := range files {
		if strings.Contains(strings.ToLower(file.Name()), strings.ToLower(fileToMatch)) {
			return dirPath + "/" + file.Name(), err
		}
	}
	return "", errors.New("No matching files.")
}

func GetAuthToken(r *http.Request) (string, error) {
	cookie, err := r.Cookie("jwt")
	if err != nil {
		return "", err
	}
	return cookie.Value, nil
}

func GetSessionToken(r *http.Request) (string, error) {
	cookie, err := r.Cookie("session_id")
	if err != nil {
		return "", err
	}
	return cookie.Value, nil
}

func VerifySession(user database.User, session database.Session, logger *slog.Logger) bool {
	expiresUTC, err := time.Parse("02/01/2006 - 15:04", session.ExpiresAt)
	if err != nil {
		logger.Error("error parsing date",
			slog.String("component", "verifysession"),
			slog.String("error", fmt.Sprintf("%+v", err)))
		return false
	}
	if user.ID == session.UserID &&
		user.AuthtokenHash.Valid &&
		user.AuthtokenHash.String == session.TokenHash &&
		expiresUTC.After(time.Now().UTC()) &&
		!session.RevokedAt.Valid {
		return true
	}
	return false
}
