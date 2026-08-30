package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

var (
	gitlabToken string
	projectID   string
)

const (
	downloadURL = "https://ayakaui.vercel.app/d"
	branch      = "seventeen"
)

type zipInfo struct {
	path string
	ts   int64
}

func init() {
	gitlabToken = os.Getenv("GITLAB_TOKEN")
	projectID = os.Getenv("PROJECTID_GITLAB")

	if gitlabToken == "" || projectID == "" {
		log.Fatal("GITLAB_TOKEN or PROJECTID_GITLAB not defined")
	}
}

func fileAlreadyExists(packageName, fileName string) (bool, error) {
	url := fmt.Sprintf(
		"https://gitlab.com/api/v4/projects/%s/packages?package_name=builds&package_version=%s",
		projectID,
		packageName,
	)

	req, _ := http.NewRequest("GET", url, nil)
	req.Header.Set("PRIVATE-TOKEN", gitlabToken)

	client := &http.Client{}
	resp, err := client.Do(req)
	if err != nil {
		return false, err
	}
	defer resp.Body.Close()

	var packages []struct {
		ID int `json:"id"`
	}

	json.NewDecoder(resp.Body).Decode(&packages)

	if len(packages) == 0 {
		return false, nil
	}

	filesURL := fmt.Sprintf(
		"https://gitlab.com/api/v4/projects/%s/packages/%d/package_files",
		projectID,
		packages[0].ID,
	)

	reqFile, _ := http.NewRequest("GET", filesURL, nil)
	reqFile.Header.Set("PRIVATE-TOKEN", gitlabToken)

	respFile, err := client.Do(reqFile)
	if err != nil {
		return false, err
	}
	defer respFile.Body.Close()

	var files []struct {
		FileName string `json:"file_name"`
	}

	json.NewDecoder(respFile.Body).Decode(&files)

	for _, file := range files {
		if file.FileName == fileName {
			return true, nil
		}
	}

	return false, nil
}

func main() {
	includeImages := flag.Bool(
		"imgs",
		true,
		"Include boot.img and vendor_boot.img",
	)

	flag.Parse()

	args := flag.Args()
	if len(args) < 1 {
		fmt.Println("Use: ./lab <device_or_path_zip>")
		os.Exit(1)
	}

	input := args[0]
	device := input

	var baseDir string
	var zipFiles []string

	if strings.HasSuffix(input, ".zip") {
		if _, err := os.Stat(input); err != nil {
			fmt.Printf("❌ File %s does not exist\n", input)
			os.Exit(1)
		}

		zipFiles = append(zipFiles, input)
		baseDir = filepath.Dir(input)
	} else {
		baseDir = filepath.Join("out/target/product", input)
		zipFiles, _ = filepath.Glob(filepath.Join(baseDir, "*.zip"))
	}

	var parsed []zipInfo

	for _, z := range zipFiles {
		base := filepath.Base(z)

		if strings.HasSuffix(strings.ToLower(base), "-ota.zip") || strings.Contains(base, "target_files") {
			continue
		}

		parts := strings.Split(base, "-")
		if len(parts) < 3 {
			continue
		}

		datePart := parts[len(parts)-2]
		timePart := strings.TrimSuffix(parts[len(parts)-1], ".zip")

		var ts int64
		fmt.Sscanf(datePart+timePart, "%d", &ts)

		parsed = append(parsed, zipInfo{
			path: z,
			ts:   ts,
		})
	}

	if len(parsed) == 0 {
		fmt.Println("❌ No valid ZIP found.")
		os.Exit(1)
	}

	sort.Slice(parsed, func(i, j int) bool {
		return parsed[i].ts > parsed[j].ts
	})

	latestZip := parsed[0].path
	zipName := filepath.Base(latestZip)
	packageVersion := strings.TrimSuffix(zipName, ".zip")

	filesToUpload := []string{
		latestZip,
	}

	if *includeImages {
		for _, image := range []string{"boot.img", "vendor_boot.img"} {
			imagePath := filepath.Join(baseDir, image)

			if _, err := os.Stat(imagePath); err == nil {
				filesToUpload = append(filesToUpload, imagePath)
			}
		}
	}

	client := &http.Client{}

	for _, filePath := range filesToUpload {
		fileName := filepath.Base(filePath)

		exists, _ := fileAlreadyExists(packageVersion, fileName)
		if exists {
			fmt.Printf("⏭ %s already exists\n", fileName)

			if strings.HasSuffix(fileName, ".zip") {
				fmt.Printf(
					"OTA_URL_RESULT: %s/%s/%s/%s\n",
					downloadURL,
					branch,
					device,
					fileName,
				)
			}
			continue
		}

		fmt.Printf("📤 Uploading %s...\n", fileName)

		file, err := os.Open(filePath)
		if err != nil {
			fmt.Println(err)
			continue
		}

		uploadURL := fmt.Sprintf(
			"https://gitlab.com/api/v4/projects/%s/packages/generic/builds/%s/%s",
			projectID,
			packageVersion,
			fileName,
		)

		req, _ := http.NewRequest("PUT", uploadURL, file)
		req.Header.Set("PRIVATE-TOKEN", gitlabToken)

		resp, err := client.Do(req)
		file.Close()

		if err == nil && (resp.StatusCode == 200 || resp.StatusCode == 201) {
			fmt.Printf("✅ Uploaded %s\n", fileName)

			if strings.HasSuffix(fileName, ".zip") {
				fmt.Printf(
					"OTA_URL_RESULT: %s/%s/%s/%s\n",
					downloadURL,
					branch,
					device,
					fileName,
				)
			}
			resp.Body.Close()
		} else {
			status := "unknown"
			if resp != nil {
				status = resp.Status
			}

			fmt.Printf("❌ Upload failed %s (%s)\n", fileName, status)
		}
	}
}
