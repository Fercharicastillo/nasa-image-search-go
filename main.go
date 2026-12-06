package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"strings"
	"time"
	"unicode"
)

const (
	searchEndpoint = "https://images-api.nasa.gov/search"
	assetEndpoint  = "https://images-api.nasa.gov/asset/"
	assetHost      = "images-assets.nasa.gov"
	maxJSONBytes   = int64(10 * 1024 * 1024)
)

const powerShellViewerScript = `
$ErrorActionPreference = 'Stop'

Add-Type -AssemblyName System.Windows.Forms
Add-Type -AssemblyName System.Drawing
[System.Windows.Forms.Application]::EnableVisualStyles()

$initialImagePath = [Environment]::GetEnvironmentVariable('NASA_IMAGE_PATH', 'Process')
$initialImageTitle = [Environment]::GetEnvironmentVariable('NASA_IMAGE_TITLE', 'Process')
$initialQuery = [Environment]::GetEnvironmentVariable('NASA_INITIAL_QUERY', 'Process')
$goExecutable = [Environment]::GetEnvironmentVariable('NASA_VIEWER_EXECUTABLE', 'Process')

if ([string]::IsNullOrWhiteSpace($initialImagePath)) {
    throw 'No se recibió la ruta de la imagen.'
}
if (-not [System.IO.File]::Exists($initialImagePath)) {
    throw "No existe la imagen: $initialImagePath"
}
if ([string]::IsNullOrWhiteSpace($goExecutable) -or -not [System.IO.File]::Exists($goExecutable)) {
    throw 'No se encontró el ejecutable de Go para realizar búsquedas desde la ventana.'
}

$searchHeight = 44
$statusHeight = 32
$minimumFormWidth = 480

$script:form = [System.Windows.Forms.Form]::new()
$script:form.StartPosition = [System.Windows.Forms.FormStartPosition]::Manual
$script:form.FormBorderStyle = [System.Windows.Forms.FormBorderStyle]::FixedSingle
$script:form.MaximizeBox = $false
$script:form.MinimizeBox = $true
$script:form.AutoScaleMode = [System.Windows.Forms.AutoScaleMode]::None

$script:searchPanel = [System.Windows.Forms.Panel]::new()
$script:searchBox = [System.Windows.Forms.TextBox]::new()
$script:searchBox.Text = $initialQuery
$script:searchButton = [System.Windows.Forms.Button]::new()
$script:searchButton.Text = 'Buscar'

$script:pictureBox = [System.Windows.Forms.PictureBox]::new()
$script:pictureBox.SizeMode = [System.Windows.Forms.PictureBoxSizeMode]::Zoom
$script:pictureBox.BackColor = [System.Drawing.Color]::Black

$script:statusLabel = [System.Windows.Forms.Label]::new()
$script:statusLabel.TextAlign = [System.Drawing.ContentAlignment]::MiddleCenter
$script:statusLabel.AutoEllipsis = $true
$script:statusLabel.BorderStyle = [System.Windows.Forms.BorderStyle]::Fixed3D

$script:searchPanel.Controls.Add($script:searchBox)
$script:searchPanel.Controls.Add($script:searchButton)
$script:form.Controls.Add($script:searchPanel)
$script:form.Controls.Add($script:pictureBox)
$script:form.Controls.Add($script:statusLabel)
$script:form.AcceptButton = $script:searchButton

$script:image = $null
$script:searchProcess = $null
$script:lastDetails = ''
$script:searchTimer = [System.Windows.Forms.Timer]::new()
$script:searchTimer.Interval = 150

function Set-ViewerImage {
    param(
        [Parameter(Mandatory = $true)][string]$ImagePath,
        [Parameter(Mandatory = $true)][string]$Title
    )

    if (-not [System.IO.File]::Exists($ImagePath)) {
        throw "No existe la imagen: $ImagePath"
    }

    $newImage = [System.Drawing.Image]::FromFile($ImagePath)
    try {
        $originalWidth = [int]$newImage.Width
        $originalHeight = [int]$newImage.Height
        if ($originalWidth -le 0 -or $originalHeight -le 0) {
            throw 'La imagen no tiene dimensiones válidas.'
        }

        $workingArea = [System.Windows.Forms.Screen]::PrimaryScreen.WorkingArea
        $frameSize = [System.Windows.Forms.SystemInformation]::FixedFrameBorderSize
        $captionHeight = [System.Windows.Forms.SystemInformation]::CaptionHeight
        $nonClientWidth = 2 * $frameSize.Width
        $nonClientHeight = (2 * $frameSize.Height) + $captionHeight

        $maximumClientWidth = [Math]::Max(1, $workingArea.Width - $nonClientWidth)
        $maximumDisplayWidth = $maximumClientWidth
        $maximumDisplayHeight = [Math]::Max(
            1,
            $workingArea.Height - $nonClientHeight - $searchHeight - $statusHeight
        )

        $widthScale = $maximumDisplayWidth / [double]$originalWidth
        $heightScale = $maximumDisplayHeight / [double]$originalHeight
        $scale = [Math]::Min(1.0, [Math]::Min($widthScale, $heightScale))

        $displayWidth = [Math]::Max(1, [int][Math]::Floor($originalWidth * $scale))
        $displayHeight = [Math]::Max(1, [int][Math]::Floor($originalHeight * $scale))
        $formWidth = [int][Math]::Min($maximumClientWidth, [Math]::Max($minimumFormWidth, $displayWidth))
        $scaleText = ($scale * 100).ToString('F2', [Globalization.CultureInfo]::InvariantCulture)
        $details = "Dimensiones originales: ${originalWidth} x ${originalHeight} px | Área de visualización: ${displayWidth} x ${displayHeight} px | Escala: ${scaleText} %"

        $oldImage = $script:image
        $script:pictureBox.Image = $null
        $script:image = $newImage
        $newImage = $null
        $script:pictureBox.Image = $script:image
        if ($oldImage -ne $null) {
            $oldImage.Dispose()
        }

        $script:form.Text = $Title
        $script:form.ClientSize = [System.Drawing.Size]::new(
            $formWidth,
            $searchHeight + $displayHeight + $statusHeight
        )

        $script:searchPanel.Location = [System.Drawing.Point]::new(0, 0)
        $script:searchPanel.Size = [System.Drawing.Size]::new($formWidth, $searchHeight)
        $script:searchBox.Location = [System.Drawing.Point]::new(8, 10)
        $script:searchBox.Size = [System.Drawing.Size]::new([Math]::Max(80, $formWidth - 114), 24)
        $script:searchButton.Location = [System.Drawing.Point]::new($formWidth - 98, 9)
        $script:searchButton.Size = [System.Drawing.Size]::new(90, 26)

        $pictureLeft = [int][Math]::Floor(($formWidth - $displayWidth) / 2)
        $script:pictureBox.Location = [System.Drawing.Point]::new($pictureLeft, $searchHeight)
        $script:pictureBox.Size = [System.Drawing.Size]::new($displayWidth, $displayHeight)

        $script:statusLabel.Location = [System.Drawing.Point]::new(0, $searchHeight + $displayHeight)
        $script:statusLabel.Size = [System.Drawing.Size]::new($formWidth, $statusHeight)
        $script:statusLabel.Text = $details
        $script:lastDetails = $details

        $left = $workingArea.Left + [int][Math]::Floor(($workingArea.Width - $script:form.Width) / 2)
        $top = $workingArea.Top + [int][Math]::Floor(($workingArea.Height - $script:form.Height) / 2)
        $script:form.Location = [System.Drawing.Point]::new($left, $top)

        [Console]::Out.WriteLine("Dimensiones originales: ${originalWidth} x ${originalHeight} px")
        [Console]::Out.WriteLine("Área de visualización: ${displayWidth} x ${displayHeight} px")
        [Console]::Out.WriteLine("Escala: ${scaleText} %")
    }
    finally {
        if ($newImage -ne $null) {
            $newImage.Dispose()
        }
    }
}

function Show-SearchError {
    param([string]$Message)

    $script:statusLabel.Text = $Message
    [void][System.Windows.Forms.MessageBox]::Show(
        $script:form,
        $Message,
        'Búsqueda de imágenes NASA',
        [System.Windows.Forms.MessageBoxButtons]::OK,
        [System.Windows.Forms.MessageBoxIcon]::Warning
    )
    if (-not [string]::IsNullOrWhiteSpace($script:lastDetails)) {
        $script:statusLabel.Text = $script:lastDetails
    }
}

function Reset-SearchControls {
    $script:searchButton.Enabled = $true
    $script:searchBox.Enabled = $true
    $script:searchBox.Focus()
}

$script:searchButton.Add_Click({
    if ($script:searchProcess -ne $null) {
        return
    }

    $query = $script:searchBox.Text.Trim()
    if ([string]::IsNullOrWhiteSpace($query)) {
        Show-SearchError 'Escribe un término para buscar.'
        return
    }

    $process = $null
    try {
        $startInfo = [System.Diagnostics.ProcessStartInfo]::new()
        $startInfo.FileName = $goExecutable
        $startInfo.UseShellExecute = $false
        $startInfo.CreateNoWindow = $true
        $startInfo.WorkingDirectory = [Environment]::CurrentDirectory
        $startInfo.RedirectStandardOutput = $true
        $startInfo.RedirectStandardError = $true
        $startInfo.EnvironmentVariables['NASA_VIEWER_INTERNAL_SEARCH'] = '1'
        $startInfo.EnvironmentVariables['NASA_VIEWER_SEARCH_QUERY'] = $query

        $process = [System.Diagnostics.Process]::new()
        $process.StartInfo = $startInfo
        if (-not $process.Start()) {
            $process.Dispose()
            throw 'No se pudo iniciar el proceso de búsqueda.'
        }

        $script:searchProcess = $process
        $script:searchButton.Enabled = $false
        $script:searchBox.Enabled = $false
        $script:statusLabel.Text = "Buscando '$query'..."
        $script:searchTimer.Start()
    }
    catch {
        if ($process -ne $null) {
            $process.Dispose()
        }
        $script:searchProcess = $null
        Reset-SearchControls
        Show-SearchError $_.Exception.Message
    }
})

$script:searchTimer.Add_Tick({
    if ($script:searchProcess -eq $null -or -not $script:searchProcess.HasExited) {
        return
    }

    $script:searchTimer.Stop()
    $completedProcess = $script:searchProcess
    $script:searchProcess = $null

    try {
        $standardOutput = $completedProcess.StandardOutput.ReadToEnd()
        $standardError = $completedProcess.StandardError.ReadToEnd().Trim()
        $exitCode = $completedProcess.ExitCode

        if ($exitCode -ne 0) {
            if ([string]::IsNullOrWhiteSpace($standardError)) {
                $standardError = "La búsqueda terminó con el código $exitCode."
            }
            throw $standardError
        }

        try {
            $result = $standardOutput | ConvertFrom-Json -ErrorAction Stop
        }
        catch {
            throw "La búsqueda devolvió una respuesta interna inválida: $($_.Exception.Message)"
        }

        if ([string]::IsNullOrWhiteSpace([string]$result.image_path) -or
            [string]::IsNullOrWhiteSpace([string]$result.title)) {
            throw 'La búsqueda no devolvió una imagen válida.'
        }

        Set-ViewerImage -ImagePath ([string]$result.image_path) -Title ([string]$result.title)
        [Console]::Out.WriteLine("Título: $($result.title)")
        [Console]::Out.WriteLine("NASA ID: $($result.nasa_id)")
        [Console]::Out.WriteLine("Enlace seleccionado: $($result.selected_url)")
        [Console]::Out.WriteLine("Archivo guardado: $($result.image_path)")
        [Console]::Out.WriteLine("JSON de búsqueda: $($result.search_json_path)")
        [Console]::Out.WriteLine("JSON del manifiesto: $($result.asset_json_path)")
    }
    catch {
        Show-SearchError $_.Exception.Message
    }
    finally {
        $completedProcess.Dispose()
        Reset-SearchControls
    }
})

$script:form.Add_FormClosing({
    param($sender, $eventArgs)

    if ($script:searchProcess -ne $null -and -not $script:searchProcess.HasExited) {
        $eventArgs.Cancel = $true
        [void][System.Windows.Forms.MessageBox]::Show(
            $script:form,
            'Espera a que termine la búsqueda antes de cerrar la ventana.',
            'Búsqueda en curso',
            [System.Windows.Forms.MessageBoxButtons]::OK,
            [System.Windows.Forms.MessageBoxIcon]::Information
        )
    }
})

try {
    Set-ViewerImage -ImagePath $initialImagePath -Title $initialImageTitle
    [void]$script:form.ShowDialog()
}
finally {
    $script:searchTimer.Stop()
    $script:searchTimer.Dispose()
    if ($script:searchProcess -ne $null) {
        $script:searchProcess.Dispose()
    }
    $script:pictureBox.Image = $null
    if ($script:image -ne $null) {
        $script:image.Dispose()
    }
    $script:form.Dispose()
}
`

type searchResponse struct {
	Collection *collection `json:"collection"`
}

type collection struct {
	Items []item `json:"items"`
}

type item struct {
	Data []imageData `json:"data"`
}

type imageData struct {
	Title  string `json:"title"`
	NASAID string `json:"nasa_id"`
}

type apiError struct {
	Reason string `json:"reason"`
}

type assetManifest struct {
	Collection *assetCollection `json:"collection"`
}

type assetCollection struct {
	Items []assetItem `json:"items"`
}

type assetItem struct {
	Href string `json:"href"`
}

type downloadResult struct {
	Title          string `json:"title"`
	NASAID         string `json:"nasa_id"`
	SelectedURL    string `json:"selected_url"`
	ImagePath      string `json:"image_path"`
	SearchJSONPath string `json:"search_json_path"`
	AssetJSONPath  string `json:"asset_json_path"`
}

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "Error:", err)
		os.Exit(1)
	}
}

func run() error {
	searchTerm := flag.String("buscar", "", "texto que se buscará en NASA Images")
	flag.Parse()

	if os.Getenv("NASA_VIEWER_INTERNAL_SEARCH") == "1" {
		result, err := searchAndDownload(os.Getenv("NASA_VIEWER_SEARCH_QUERY"))
		if err != nil {
			return err
		}
		if err := json.NewEncoder(os.Stdout).Encode(result); err != nil {
			return fmt.Errorf("no se pudo devolver el resultado de la búsqueda a la ventana: %w", err)
		}
		return nil
	}

	query := strings.TrimSpace(*searchTerm)
	result, err := searchAndDownload(query)
	if err != nil {
		return err
	}
	printDownloadResult(result)

	executable, err := os.Executable()
	if err != nil {
		return fmt.Errorf("no se pudo localizar el ejecutable para las búsquedas de la ventana: %w", err)
	}

	return showImageWithPowerShell(result.ImagePath, result.Title, query, executable)
}

func searchAndDownload(query string) (downloadResult, error) {
	query = strings.TrimSpace(query)
	if query == "" {
		return downloadResult{}, errors.New("debe indicar una búsqueda con -buscar, por ejemplo: go run . -buscar \"apollo 11\"")
	}

	apiClient := &http.Client{Timeout: 15 * time.Second}
	firstResult, searchJSON, err := searchFirstImage(apiClient, query)
	if err != nil {
		return downloadResult{}, err
	}

	manifest, assetJSON, err := fetchAssetManifest(apiClient, firstResult.NASAID)
	if err != nil {
		return downloadResult{}, err
	}

	originalURL, err := selectOriginalURL(manifest)
	if err != nil {
		return downloadResult{}, err
	}

	downloadDirectory, err := filepath.Abs("descargas")
	if err != nil {
		return downloadResult{}, fmt.Errorf("no se pudo resolver la carpeta de descargas: %w", err)
	}
	if err := os.MkdirAll(downloadDirectory, 0o755); err != nil {
		return downloadResult{}, fmt.Errorf("no se pudo preparar la carpeta de descargas: %w", err)
	}

	downloadClient := &http.Client{
		Timeout:       5 * time.Minute,
		CheckRedirect: checkAssetRedirect,
	}
	temporaryImage, extension, err := downloadOriginal(downloadClient, originalURL, downloadDirectory)
	if err != nil {
		return downloadResult{}, err
	}
	defer os.Remove(temporaryImage)

	downloadTime := time.Now().Local()
	baseName := buildBaseName(firstResult.Title, firstResult.NASAID, downloadTime)
	imagePath := filepath.Join(downloadDirectory, baseName+extension)
	searchJSONPath := filepath.Join(downloadDirectory, baseName+"_search.json")
	assetJSONPath := filepath.Join(downloadDirectory, baseName+"_asset.json")

	if err := saveArtifacts(temporaryImage, imagePath, searchJSONPath, searchJSON, assetJSONPath, assetJSON); err != nil {
		return downloadResult{}, err
	}

	return downloadResult{
		Title:          firstResult.Title,
		NASAID:         firstResult.NASAID,
		SelectedURL:    originalURL,
		ImagePath:      imagePath,
		SearchJSONPath: searchJSONPath,
		AssetJSONPath:  assetJSONPath,
	}, nil
}

func printDownloadResult(result downloadResult) {
	fmt.Println("Título:", result.Title)
	fmt.Println("NASA ID:", result.NASAID)
	fmt.Println("Enlace seleccionado:", result.SelectedURL)
	fmt.Println("Archivo guardado:", result.ImagePath)
	fmt.Println("JSON de búsqueda:", result.SearchJSONPath)
	fmt.Println("JSON del manifiesto:", result.AssetJSONPath)
}

func showImageWithPowerShell(imagePath, title, initialQuery, executable string) error {
	command := exec.Command(
		"powershell.exe",
		"-NoProfile",
		"-STA",
		"-Command",
		powerShellViewerScript,
	)
	command.Env = append(
		os.Environ(),
		"NASA_IMAGE_PATH="+imagePath,
		"NASA_IMAGE_TITLE="+title,
		"NASA_INITIAL_QUERY="+initialQuery,
		"NASA_VIEWER_EXECUTABLE="+executable,
	)
	command.Stdout = os.Stdout
	command.Stderr = os.Stderr

	if err := command.Run(); err != nil {
		return fmt.Errorf("no se pudo mostrar la imagen con Windows Forms: %w", err)
	}
	return nil
}

func searchFirstImage(client *http.Client, query string) (imageData, []byte, error) {
	requestURL, err := url.Parse(searchEndpoint)
	if err != nil {
		return imageData{}, nil, fmt.Errorf("no se pudo preparar la URL de búsqueda: %w", err)
	}

	parameters := requestURL.Query()
	parameters.Set("q", query)
	parameters.Set("media_type", "image")
	parameters.Set("page_size", "1")
	requestURL.RawQuery = parameters.Encode()

	rawJSON, err := fetchJSON(client, requestURL.String(), "realizar la búsqueda")
	if err != nil {
		return imageData{}, nil, err
	}

	var result searchResponse
	if err := json.Unmarshal(rawJSON, &result); err != nil {
		return imageData{}, nil, fmt.Errorf("no se pudo interpretar la respuesta JSON de búsqueda: %w", err)
	}
	if result.Collection == nil {
		return imageData{}, nil, errors.New("la respuesta de búsqueda no contiene la colección esperada")
	}
	if len(result.Collection.Items) == 0 {
		return imageData{}, nil, fmt.Errorf("no se encontraron imágenes para %q", query)
	}
	if len(result.Collection.Items[0].Data) == 0 {
		return imageData{}, nil, errors.New("el primer resultado de NASA no contiene datos")
	}

	firstResult := result.Collection.Items[0].Data[0]
	if strings.TrimSpace(firstResult.Title) == "" || strings.TrimSpace(firstResult.NASAID) == "" {
		return imageData{}, nil, errors.New("el primer resultado de NASA no contiene título o nasa_id")
	}

	return firstResult, rawJSON, nil
}

func fetchAssetManifest(client *http.Client, nasaID string) (assetManifest, []byte, error) {
	manifestURL := assetEndpoint + url.PathEscape(nasaID)
	rawJSON, err := fetchJSON(client, manifestURL, "consultar el manifiesto del recurso")
	if err != nil {
		return assetManifest{}, nil, err
	}

	var manifest assetManifest
	if err := json.Unmarshal(rawJSON, &manifest); err != nil {
		return assetManifest{}, nil, fmt.Errorf("no se pudo interpretar el JSON del manifiesto: %w", err)
	}
	if manifest.Collection == nil {
		return assetManifest{}, nil, errors.New("el manifiesto no contiene la colección esperada")
	}

	return manifest, rawJSON, nil
}

func fetchJSON(client *http.Client, requestURL, action string) ([]byte, error) {
	response, err := client.Get(requestURL)
	if err != nil {
		return nil, connectionError(action, err)
	}
	defer response.Body.Close()

	body, err := readLimited(response.Body, maxJSONBytes)
	if err != nil {
		return nil, fmt.Errorf("no se pudo leer el JSON al %s: %w", action, err)
	}
	if response.StatusCode < http.StatusOK || response.StatusCode >= http.StatusMultipleChoices {
		return nil, httpResponseError(response.StatusCode, body)
	}

	return body, nil
}

func readLimited(reader io.Reader, limit int64) ([]byte, error) {
	data, err := io.ReadAll(io.LimitReader(reader, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > limit {
		return nil, fmt.Errorf("la respuesta supera el límite de %d bytes", limit)
	}
	return data, nil
}

func httpResponseError(statusCode int, body []byte) error {
	var nasaError apiError
	if json.Unmarshal(body, &nasaError) == nil && strings.TrimSpace(nasaError.Reason) != "" {
		return fmt.Errorf("NASA respondió con HTTP %d (%s): %s", statusCode, http.StatusText(statusCode), nasaError.Reason)
	}
	return fmt.Errorf("NASA respondió con HTTP %d (%s)", statusCode, http.StatusText(statusCode))
}

func connectionError(action string, err error) error {
	var networkError net.Error
	if errors.As(err, &networkError) && networkError.Timeout() {
		return fmt.Errorf("error de conexión con NASA al %s: tiempo de espera agotado: %w", action, err)
	}
	return fmt.Errorf("error de conexión con NASA al %s: %w", action, err)
}

func selectOriginalURL(manifest assetManifest) (string, error) {
	foundOriginal := false
	var invalidURL error

	for _, candidate := range manifest.Collection.Items {
		parsed, err := url.Parse(strings.TrimSpace(candidate.Href))
		if err != nil {
			continue
		}
		if !strings.Contains(strings.ToLower(parsed.Path), "~orig") {
			continue
		}

		foundOriginal = true
		normalized, err := normalizeAssetURL(parsed)
		if err != nil {
			invalidURL = err
			continue
		}
		return normalized, nil
	}

	if foundOriginal && invalidURL != nil {
		return "", fmt.Errorf("el manifiesto contiene un original, pero su enlace no es seguro: %w", invalidURL)
	}
	return "", errors.New("el manifiesto no contiene un recurso original compatible")
}

func normalizeAssetURL(assetURL *url.URL) (string, error) {
	if !assetURL.IsAbs() {
		return "", errors.New("el enlace del original no es una URL absoluta")
	}

	switch strings.ToLower(assetURL.Scheme) {
	case "http":
		assetURL.Scheme = "https"
	case "https":
	default:
		return "", fmt.Errorf("el enlace del original usa el esquema %q", assetURL.Scheme)
	}

	if err := validateAssetURL(assetURL); err != nil {
		return "", err
	}
	return assetURL.String(), nil
}

func validateAssetURL(assetURL *url.URL) error {
	if !strings.EqualFold(assetURL.Scheme, "https") {
		return errors.New("el enlace del original no usa HTTPS")
	}
	if assetURL.User != nil {
		return errors.New("el enlace del original contiene credenciales")
	}
	if !strings.EqualFold(assetURL.Hostname(), assetHost) {
		return fmt.Errorf("el enlace del original pertenece al host %q", assetURL.Hostname())
	}
	if port := assetURL.Port(); port != "" && port != "443" {
		return fmt.Errorf("el enlace del original usa el puerto no permitido %q", port)
	}
	return nil
}

func checkAssetRedirect(request *http.Request, previous []*http.Request) error {
	if len(previous) >= 10 {
		return errors.New("se superó el límite de redirecciones")
	}
	if err := validateAssetURL(request.URL); err != nil {
		return fmt.Errorf("redirección rechazada: %w", err)
	}
	return nil
}

func downloadOriginal(client *http.Client, originalURL, directory string) (string, string, error) {
	response, err := client.Get(originalURL)
	if err != nil {
		return "", "", connectionError("descargar el original", err)
	}
	defer response.Body.Close()

	if err := validateAssetURL(response.Request.URL); err != nil {
		return "", "", fmt.Errorf("la respuesta final del original no es segura: %w", err)
	}
	if response.StatusCode < http.StatusOK || response.StatusCode >= http.StatusMultipleChoices {
		body, _ := readLimited(response.Body, 1024*1024)
		return "", "", httpResponseError(response.StatusCode, body)
	}

	temporaryFile, err := os.CreateTemp(directory, ".nasa-image-*.part")
	if err != nil {
		return "", "", fmt.Errorf("no se pudo crear el archivo temporal de imagen: %w", err)
	}
	temporaryPath := temporaryFile.Name()
	closed := false
	keep := false
	defer func() {
		if !closed {
			_ = temporaryFile.Close()
		}
		if !keep {
			_ = os.Remove(temporaryPath)
		}
	}()

	written, err := io.Copy(temporaryFile, response.Body)
	if err != nil {
		return "", "", fmt.Errorf("no se pudo guardar el original completo: %w", err)
	}
	if err := temporaryFile.Close(); err != nil {
		return "", "", fmt.Errorf("no se pudo cerrar el archivo temporal de imagen: %w", err)
	}
	closed = true
	if written == 0 {
		return "", "", errors.New("el original descargado está vacío")
	}

	extension, err := detectImageExtension(temporaryPath, response.Request.URL.Path)
	if err != nil {
		return "", "", err
	}

	keep = true
	return temporaryPath, extension, nil
}

func detectImageExtension(filename, sourcePath string) (string, error) {
	file, err := os.Open(filename)
	if err != nil {
		return "", fmt.Errorf("no se pudo comprobar el formato del original: %w", err)
	}
	defer file.Close()

	_, format, err := image.DecodeConfig(file)
	if err != nil {
		return "", fmt.Errorf("el original no es un JPEG, PNG o GIF válido según sus bytes: %w", err)
	}

	sourceExtension := strings.ToLower(path.Ext(sourcePath))
	switch strings.ToLower(format) {
	case "jpeg":
		if sourceExtension == ".jpg" || sourceExtension == ".jpeg" {
			return sourceExtension, nil
		}
		return ".jpg", nil
	case "png":
		return ".png", nil
	case "gif":
		return ".gif", nil
	default:
		return "", fmt.Errorf("el formato real %q no es compatible; se requiere JPEG, PNG o GIF", format)
	}
}

func buildBaseName(title, nasaID string, downloadTime time.Time) string {
	nameSource := title
	if strings.TrimSpace(nameSource) == "" {
		nameSource = nasaID
	}
	safeTitle := sanitizeWindowsName(nameSource)
	return fmt.Sprintf(
		"%s_%s_%02d_%09d",
		safeTitle,
		downloadTime.Format("2006.01.02"),
		downloadTime.Second(),
		downloadTime.Nanosecond(),
	)
}

func sanitizeWindowsName(name string) string {
	var cleaned strings.Builder
	lastWasReplacement := false

	for _, character := range strings.TrimSpace(name) {
		invalid := unicode.IsControl(character) || strings.ContainsRune(`<>:"/\|?*`, character)
		if invalid {
			if !lastWasReplacement {
				cleaned.WriteByte('_')
			}
			lastWasReplacement = true
			continue
		}
		cleaned.WriteRune(character)
		lastWasReplacement = false
	}

	result := strings.TrimSpace(strings.TrimRight(cleaned.String(), " ."))
	runes := []rune(result)
	if len(runes) > 100 {
		result = strings.TrimRight(string(runes[:100]), " .")
	}
	if result == "" {
		result = "imagen"
	}
	if isWindowsReservedName(result) {
		result = "_" + result
	}
	return result
}

func isWindowsReservedName(name string) bool {
	upperName := strings.ToUpper(strings.TrimRight(name, " ."))
	if dot := strings.IndexRune(upperName, '.'); dot >= 0 {
		upperName = upperName[:dot]
	}

	switch upperName {
	case "CON", "PRN", "AUX", "NUL",
		"COM1", "COM2", "COM3", "COM4", "COM5", "COM6", "COM7", "COM8", "COM9",
		"LPT1", "LPT2", "LPT3", "LPT4", "LPT5", "LPT6", "LPT7", "LPT8", "LPT9":
		return true
	default:
		return false
	}
}

func saveArtifacts(
	temporaryImage string,
	imagePath string,
	searchJSONPath string,
	searchJSON []byte,
	assetJSONPath string,
	assetJSON []byte,
) (err error) {
	finalPaths := []string{imagePath, searchJSONPath, assetJSONPath}
	for _, finalPath := range finalPaths {
		if _, statErr := os.Lstat(finalPath); statErr == nil {
			return fmt.Errorf("no se sobrescribió el archivo existente %q", finalPath)
		} else if !errors.Is(statErr, os.ErrNotExist) {
			return fmt.Errorf("no se pudo comprobar el destino %q: %w", finalPath, statErr)
		}
	}

	createdFiles := make([]string, 0, len(finalPaths))
	defer func() {
		if err != nil {
			for _, createdFile := range createdFiles {
				_ = os.Remove(createdFile)
			}
		}
	}()

	if err = writeFileAtomically(searchJSONPath, searchJSON); err != nil {
		return fmt.Errorf("no se pudo guardar el JSON de búsqueda: %w", err)
	}
	createdFiles = append(createdFiles, searchJSONPath)

	if err = writeFileAtomically(assetJSONPath, assetJSON); err != nil {
		return fmt.Errorf("no se pudo guardar el JSON del manifiesto: %w", err)
	}
	createdFiles = append(createdFiles, assetJSONPath)

	if err = os.Rename(temporaryImage, imagePath); err != nil {
		return fmt.Errorf("no se pudo publicar la imagen descargada: %w", err)
	}
	createdFiles = append(createdFiles, imagePath)

	return nil
}

func writeFileAtomically(filename string, data []byte) error {
	temporaryFile, err := os.CreateTemp(filepath.Dir(filename), ".nasa-json-*.part")
	if err != nil {
		return err
	}
	temporaryPath := temporaryFile.Name()
	closed := false
	moved := false
	defer func() {
		if !closed {
			_ = temporaryFile.Close()
		}
		if !moved {
			_ = os.Remove(temporaryPath)
		}
	}()

	written, err := temporaryFile.Write(data)
	if err != nil {
		return err
	}
	if written != len(data) {
		return io.ErrShortWrite
	}
	if err := temporaryFile.Close(); err != nil {
		return err
	}
	closed = true
	if err := os.Rename(temporaryPath, filename); err != nil {
		return err
	}
	moved = true
	return nil
}
