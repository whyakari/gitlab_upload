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
	url := fmt.Sprintf("https://gitlab.com/api/v4/projects/%s/packages?package_name=builds&package_version=%s",
		projectID, packageName)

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

	filesUrl := fmt.Sprintf("https://gitlab.com/api/v4/projects/%s/packages/%d/package_files", projectID, packages[0].ID)
	reqFile, _ := http.NewRequest("GET", filesUrl, nil)
	reqFile.Header.Set("PRIVATE-TOKEN", gitlabToken)

	respFile, _ := client.Do(reqFile)
	if respFile != nil {
		defer respFile.Body.Close()
		var files []struct {
			FileName string `json:"file_name"`
		}
		json.NewDecoder(respFile.Body).Decode(&files)

		for _, f := range files {
			if f.FileName == fileName {
				return true, nil
			}
		}
	}
	return false, nil
}

func main() {
	includeImages := flag.Bool("imgs", false, "Include boot.img and vendor_boot.img in the upload if they exist.")
	flag.Parse()

	args := flag.Args()
	if len(args) < 1 {
		fmt.Println("Use: ./lab [-imgs] <device_or_path_zip>")
		fmt.Println("Exemple 1: ./lab miatoll")
		fmt.Println("Exemple 2: ./lab -imgs miatoll")
		fmt.Println("Exemple 3: ./lab -imgs /path/do/file.zip")
		os.Exit(1)
	}

	input := args[0]
	var baseDir string
	var zipFiles []string

	if strings.HasSuffix(input, ".zip") {
		if _, err := os.Stat(input); err == nil {
			zipFiles = append(zipFiles, input)
			baseDir = filepath.Dir(input)
		} else {
			fmt.Printf("❌ File %s does not found.\n", input)
			os.Exit(1)
		}
	} else {
		baseDir = fmt.Sprintf("out/target/product/%s", input)
		zipPattern := filepath.Join(baseDir, "*.zip")
		zipFiles, _ = filepath.Glob(zipPattern)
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
		tsStr := datePart + timePart
		var ts int64
		fmt.Sscanf(tsStr, "%d", &ts)

		parsed = append(parsed, zipInfo{path: z, ts: ts})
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

	filesToUpload := []string{latestZip}

	if *includeImages {
		bootImg := filepath.Join(baseDir, "boot.img")
		vendorBootImg := filepath.Join(baseDir, "vendor_boot.img")

		if _, err := os.Stat(bootImg); err == nil {
			filesToUpload = append(filesToUpload, bootImg)
		}
		if _, err := os.Stat(vendorBootImg); err == nil {
			filesToUpload = append(filesToUpload, vendorBootImg)
		}
	}

	client := &http.Client{}
	for _, f := range filesToUpload {
		currName := filepath.Base(f)
		
		exists, _ := fileAlreadyExists(packageVersion, currName)
		if exists {
			fmt.Printf("⏭ %s already exists in package %s. Skipping.\n", currName, packageVersion)
			if strings.HasSuffix(currName, ".zip") {
				fmt.Printf("OTA_URL_RESULT: https://gitlab.com/api/v4/projects/%s/packages/generic/builds/%s/%s\n", 
					projectID, packageVersion, currName)
			}
			continue
		}

		fmt.Printf("📤 Uploading: %s to package %s...\n", currName, packageVersion)
		
		file, err := os.Open(f)
		if err != nil {
			fmt.Printf("❌ Error opening %s: %v\n", currName, err)
			continue
		}

		uploadURL := fmt.Sprintf("https://gitlab.com/api/v4/projects/%s/packages/generic/builds/%s/%s", 
			projectID, packageVersion, currName)

		req, _ := http.NewRequest("PUT", uploadURL, file)
		req.Header.Set("PRIVATE-TOKEN", gitlabToken)

		resp, err := client.Do(req)
		if err == nil && (resp.StatusCode == 201 || resp.StatusCode == 200) {
			fmt.Printf("✅ %s uploaded successfully.\n", currName)
			if strings.HasSuffix(currName, ".zip") {
				fmt.Printf("OTA_URL_RESULT: %s\n", uploadURL)
			}
			resp.Body.Close()
		} else {
			status := "unknown"
			if resp != nil { status = resp.Status }
			fmt.Printf("❌ Failed to upload %s (Status: %s)\n", currName, status)
		}
		file.Close()
	}
}
