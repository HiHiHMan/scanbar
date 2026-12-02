package main

import (
	"context"
	"archive/zip"
	"bytes"
	"encoding/csv"
	"encoding/xml"
	"io"
	"mime/multipart"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"path"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	_ "github.com/microsoft/go-mssqldb"
	"github.com/joho/godotenv"
	"github.com/kardianos/service"
)

// Settings: edit these defaults here, or override them with values in the local conf.env file.
var (
	defaultDBHost     = "192.168.123.45"
	defaultDBPort     = "1433"
	defaultDBName     = "Inventory"
	defaultDBUser     = "" // Prefer setting DB_USER in conf.env
	defaultDBPassword = "" // Prefer setting DB_PASSWORD in conf.env
	defaultAPIAddr    = ":8080"
)

type app struct {
	db *sql.DB
}

type apiError struct {
	Error string `json:"error"`
}

// program implements service.Interface for Windows Service management.
type program struct {
	server *http.Server
	db     *sql.DB
}

func (p *program) Start(s service.Service) error {
	go p.run()
	return nil
}

func (p *program) run() {
	addr := env("API_ADDR", defaultAPIAddr)
	db, err := openDatabase()
	if err != nil {
		log.Fatalf("database configuration error: %v", err)
	}
	p.db = db

	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	if err := db.PingContext(ctx); err != nil {
		log.Fatalf("cannot connect to SQL Server: %v", err)
	}

	a := &app{db: db}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/health", a.health)
	mux.HandleFunc("GET /api/labels", a.labels)
	mux.HandleFunc("GET /api/labels/search", a.searchLabels)
	mux.HandleFunc("GET /api/label-print-list", a.labelPrintList)
	mux.HandleFunc("GET /api/label-print-list-transfer", a.transferLabelPrintList)
	mux.HandleFunc("POST /api/label-print-list", a.manageLabelPrintList)
	mux.HandleFunc("POST /api/label-print-list-transfer", a.manageTransferLabelPrintList)
	mux.HandleFunc("POST /api/label-transfer/import", a.importTransferLabels)
	mux.HandleFunc("GET /api/label-transfer/records", a.transferImportRecords)
	mux.HandleFunc("GET /transfer-import", serveTransferImport)
	mux.Handle("GET /style/", http.StripPrefix("/style/", http.FileServer(http.Dir("style"))))
	mux.Handle("GET /js/", http.StripPrefix("/js/", http.FileServer(http.Dir("js"))))
	mux.Handle("GET /font/", http.StripPrefix("/font/", http.FileServer(http.Dir("font"))))
	mux.HandleFunc("GET /", serveIndex)

	p.server = &http.Server{
		Addr:              addr,
		Handler:           securityHeaders(mux),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       15 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       60 * time.Second,
	}

	log.Printf("Scanbar running at http://localhost%s", addr)
	if err := p.server.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		log.Fatalf("HTTP server error: %v", err)
	}
}

func (p *program) Stop(s service.Service) error {
	if p.server != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = p.server.Shutdown(ctx)
	}
	if p.db != nil {
		_ = p.db.Close()
	}
	log.Println("Scanbar service stopped.")
	return nil
}

func main() {
	// 1. ลองโหลด conf.env จากโฟลเดอร์ปัจจุบันก่อน (สำหรับตอนใช้ go run)
	_ = godotenv.Load("conf.env")

	// 2. จัดการเรื่อง Path ของไฟล์ .exe และโหลด conf.env จากโฟลเดอร์เดียวกัน (สำหรับตอนรันจริง / Service)
	if ex, err := os.Executable(); err == nil {
		exeDir := filepath.Dir(ex)
		envPath := filepath.Join(exeDir, "conf.env")
		if err := godotenv.Load(envPath); err == nil {
			log.Printf("โหลดไฟล์ conf.env สำเร็จจากพาธ: %s", envPath)
		}
		// Keep the project directory when running interactively (including go run .).
		// A Windows Service starts from a system directory, so switch to the executable directory.
		if !service.Interactive() {
			if err := os.Chdir(exeDir); err != nil {
				log.Fatalf("change working directory to %s: %v", exeDir, err)
			}
		}
	}

	// เช็คและกำหนดค่าพอร์ต API_ADDR หากยังไม่ได้กำหนด
	if os.Getenv("API_ADDR") == "" {
		os.Setenv("API_ADDR", defaultAPIAddr)
	}

	svcConfig := &service.Config{
		Name:        "Port4071_ScanBarService",
		DisplayName: "Port:4071-ScanBar Web Service",
		Description: "Port:4071-Inventory and Label Printing Web Service.",
	}

	prg := &program{}
	s, err := service.New(prg, svcConfig)
	if err != nil {
		log.Fatal(err)
	}

	if len(os.Args) > 1 {
		switch os.Args[1] {
		case "install":
			err = s.Install()
			if err != nil {
				log.Fatal(err)
			}
			fmt.Println("Service Installed Successfully")
			return

		case "uninstall", "remove":
			err = s.Uninstall()
			if err != nil {
				log.Fatal(err)
			}
			fmt.Println("Service Uninstalled Successfully")
			return

		case "start":
			err = s.Start()
			if err != nil {
				log.Fatal(err)
			}
			fmt.Println("Service Started Successfully")
			return

		case "stop":
			err = s.Stop()
			if err != nil {
				log.Fatal(err)
			}
			fmt.Println("Service Stopped Successfully")
			return
		}
	}

	err = s.Run()
	if err != nil {
		log.Fatal(err)
	}
}

func openDatabase() (*sql.DB, error) {
	host := strings.TrimSpace(env("DB_HOST", defaultDBHost))
	portText := env("DB_PORT", defaultDBPort)
	port, err := strconv.Atoi(portText)
	if err != nil || port < 1 || port > 65535 {
		return nil, errors.New("DB_PORT must be a valid TCP port")
	}
	database := strings.TrimSpace(env("DB_NAME", defaultDBName))
	user := env("DB_USER", defaultDBUser)
	password := env("DB_PASSWORD", defaultDBPassword)
	if user == "" || password == "" {
		return nil, errors.New("set DB_USER and DB_PASSWORD environment variables")
	}

	connString := fmt.Sprintf("sqlserver://%s:%s@%s:%d?database=%s&encrypt=true&TrustServerCertificate=true",
		urlEscape(user), urlEscape(password), host, port, urlEscape(database))
	db, err := sql.Open("sqlserver", connString)
	if err != nil {
		return nil, fmt.Errorf("open SQL Server connection: %w", err)
	}
	db.SetMaxOpenConns(10)
	db.SetMaxIdleConns(5)
	db.SetConnMaxLifetime(30 * time.Minute)
	return db, nil
}

func urlEscape(value string) string {
	return strings.ReplaceAll(urlQueryEscape(value), "+", "%20")
}

func urlQueryEscape(value string) string {
	return url.QueryEscape(value)
}

func env(key, fallback string) string {
	if value := os.Getenv(key); value != "" {
		return value
	}
	return fallback
}

func (a *app) health(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
	defer cancel()
	if err := a.db.PingContext(ctx); err != nil {
		writeJSON(w, http.StatusServiceUnavailable, apiError{Error: "database unavailable"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok", "database": "connected"})
}

func (a *app) labels(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()

	rows, err := a.db.QueryContext(ctx,
		"EXEC [dbo].[Label_prints] @Action = @p1",
		"getlabels",
	)
	if err != nil {
		log.Printf("query labels failed: %v", err)
		writeJSON(w, http.StatusInternalServerError, apiError{Error: "failed to read label records; check database permissions and table schema"})
		return
	}
	defer rows.Close()

	columns, err := rows.Columns()
	if err != nil {
		log.Printf("read columns failed: %v", err)
		writeJSON(w, http.StatusInternalServerError, apiError{Error: "failed to read table columns"})
		return
	}

	data := make([]map[string]any, 0)
	for rows.Next() {
		values := make([]any, len(columns))
		dest := make([]any, len(columns))
		for i := range values {
			dest[i] = &values[i]
		}
		if err := rows.Scan(dest...); err != nil {
			log.Printf("scan label row failed: %v", err)
			writeJSON(w, http.StatusInternalServerError, apiError{Error: "failed to read a label record"})
			return
		}

		item := make(map[string]any, len(columns))
		for i, column := range columns {
			value := values[i]
			if bytes, ok := value.([]byte); ok {
				value = string(bytes)
			}
			item[column] = value
		}
		data = append(data, item)
	}
	if err := rows.Err(); err != nil {
		log.Printf("iterate label rows failed: %v", err)
		writeJSON(w, http.StatusInternalServerError, apiError{Error: "failed while reading label records"})
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"count": len(data),
		"data":  data,
	})
}

func (a *app) searchLabels(w http.ResponseWriter, r *http.Request) {
	productID := strings.TrimSpace(r.URL.Query().Get("productID"))
	category := strings.TrimSpace(r.URL.Query().Get("category"))
	iDate := strings.TrimSpace(r.URL.Query().Get("iDate"))
	if category == "Label งานโอน" {
		if _, err := time.Parse("2006-01-02", iDate); err != nil {
			writeJSON(w, http.StatusBadRequest, apiError{Error: "iDate must use YYYY-MM-DD for Label งานโอน"})
			return
		}
	}
	if productID == "" {
		writeJSON(w, http.StatusBadRequest, apiError{Error: "productID query parameter is required"})
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()

	rows, err := a.db.QueryContext(ctx,
		"EXEC [dbo].[Label_prints] @Action = @p1, @ProductID = @p2, @Category = @p3, @IDate = @p4",
		"searchlabels",
		productID,
		nullableString(category),
		nullableString(iDate),
	)
	if err != nil {
		log.Printf("search labels by productID failed: %v", err)
		writeJSON(w, http.StatusInternalServerError, apiError{Error: "failed to search label records; check productID column and database permissions"})
		return
	}
	defer rows.Close()

	columns, err := rows.Columns()
	if err != nil {
		log.Printf("read search result columns failed: %v", err)
		writeJSON(w, http.StatusInternalServerError, apiError{Error: "failed to read search result columns"})
		return
	}

	data := make([]map[string]any, 0)
	for rows.Next() {
		values := make([]any, len(columns))
		dest := make([]any, len(columns))
		for i := range values {
			dest[i] = &values[i]
		}
		if err := rows.Scan(dest...); err != nil {
			log.Printf("scan search result row failed: %v", err)
			writeJSON(w, http.StatusInternalServerError, apiError{Error: "failed to read a search result"})
			return
		}

		item := make(map[string]any, len(columns))
		for i, column := range columns {
			value := values[i]
			if bytes, ok := value.([]byte); ok {
				value = string(bytes)
			}
			item[column] = value
		}
		data = append(data, item)
	}
	if err := rows.Err(); err != nil {
		log.Printf("iterate search results failed: %v", err)
		writeJSON(w, http.StatusInternalServerError, apiError{Error: "failed while searching label records"})
		return
	}
	if len(data) == 0 {
		writeJSON(w, http.StatusNotFound, apiError{Error: "no label records found for this productID"})
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"count": len(data),
		"data":  data,
	})
}

func (a *app) transferLabelPrintList(w http.ResponseWriter, r *http.Request) {
	iDate := strings.TrimSpace(r.URL.Query().Get("iDate"))
	if _, err := time.Parse("2006-01-02", iDate); err != nil {
		writeJSON(w, http.StatusBadRequest, apiError{Error: "iDate must use YYYY-MM-DD"})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()

	rows, err := a.db.QueryContext(ctx,
		"EXEC [dbo].[Label_prints] @Action = @p1, @IDate = @p2",
		"getprintlistTransfer",
		iDate,
	)
	if err != nil {
		log.Printf("read transfer label print list failed: %v", err)
		writeJSON(w, http.StatusInternalServerError, apiError{Error: "failed to read saved transfer Box items"})
		return
	}
	defer rows.Close()

	data := make([]map[string]any, 0)
	for rows.Next() {
		var barcode, category, iDateValue, productID, description, wh, location sql.NullString
		var createdAt, qty any
		if err := rows.Scan(&barcode, &category, &createdAt, &iDateValue, &productID, &description, &wh, &location, &qty); err != nil {
			log.Printf("scan transfer label print list failed: %v", err)
			writeJSON(w, http.StatusInternalServerError, apiError{Error: "failed to read a saved transfer Box item"})
			return
		}
		if value, ok := qty.([]byte); ok {
			qty = string(value)
		}
		data = append(data, map[string]any{
			"Barcode": barcode.String, "Category": category.String, "CreateAt": createdAt, "IDate": iDateValue.String,
			"ProductID": productID.String, "Description": description.String,
			"Wh": wh.String, "Location": location.String, "Qty": qty,
		})
	}
	if err := rows.Err(); err != nil {
		log.Printf("iterate transfer label print list failed: %v", err)
		writeJSON(w, http.StatusInternalServerError, apiError{Error: "failed while reading saved transfer Box items"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"count": len(data), "data": data})
}

func (a *app) labelPrintList(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()

	rows, err := a.db.QueryContext(ctx,
		"EXEC [dbo].[Label_prints] @Action = @p1",
		"getprintlist",
	)
	if err != nil {
		log.Printf("read label print list failed: %v", err)
		writeJSON(w, http.StatusInternalServerError, apiError{Error: "failed to read saved Box items"})
		return
	}
	defer rows.Close()

	data := make([]map[string]any, 0)
	for rows.Next() {
		var barcode, category sql.NullString
		var createdAt any
		var productID, description, barcodeNo, location, psize1, psize2, psize3 sql.NullString
		if err := rows.Scan(&barcode, &category, &createdAt, &productID, &description, &barcodeNo, &location, &psize1, &psize2, &psize3); err != nil {
			log.Printf("scan label print list failed: %v", err)
			writeJSON(w, http.StatusInternalServerError, apiError{Error: "failed to read a saved Box item"})
			return
		}
		data = append(data, map[string]any{
			"Barcode": barcode.String, "Category": category.String, "CreateAt": createdAt,
			"ProductID": productID.String, "Description": description.String, "BarcodeNo": barcodeNo.String,
			"Location": location.String, "PSize1": psize1.String, "PSize2": psize2.String, "PSize3": psize3.String,
		})
	}
	if err := rows.Err(); err != nil {
		log.Printf("iterate label print list failed: %v", err)
		writeJSON(w, http.StatusInternalServerError, apiError{Error: "failed while reading saved Box items"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"count": len(data), "data": data})
}

type labelPrintListRequest struct {
	Action    string `json:"action"`
	Barcode   string `json:"barcode"`
	Category  string `json:"category"`
	ProductID string `json:"productID"`
	IDate     string `json:"iDate"`
}

func (a *app) manageLabelPrintList(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	var req labelPrintListRequest
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, apiError{Error: "invalid JSON request body"})
		return
	}

	req.Action = strings.ToLower(strings.TrimSpace(req.Action))
	req.Barcode = strings.TrimSpace(req.Barcode)
	req.Category = strings.TrimSpace(req.Category)
	validCategories := map[string]bool{"Label Repack": true, "Label ประตูรับ": true, "Label หน้าโหลด": true}

	switch req.Action {
	case "insert":
		if req.Barcode == "" || !validCategories[req.Category] {
			writeJSON(w, http.StatusBadRequest, apiError{Error: "barcode and a valid category (Label Repack, Label ประตูรับ, Label หน้าโหลด) are required"})
			return
		}
	case "delete":
		if req.Barcode == "" || !validCategories[req.Category] {
			writeJSON(w, http.StatusBadRequest, apiError{Error: "barcode and category are required to remove one item"})
			return
		}
	case "clearcategory":
		if !validCategories[req.Category] {
			writeJSON(w, http.StatusBadRequest, apiError{Error: "a valid category (Label Repack, Label ประตูรับ, Label หน้าโหลด) is required"})
			return
		}
	case "builddata":
		// No additional parameters required.
	default:
		writeJSON(w, http.StatusBadRequest, apiError{Error: "action must be insert, delete, clearCategory, or buildData"})
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	procedureAction := req.Action
	if procedureAction == "clearcategory" {
		procedureAction = "delete"
	}
	_, err := a.db.ExecContext(ctx,
		"EXEC [dbo].[Label_prints] @Action = @p1, @Barcode = @p2, @Category = @p3",
		procedureAction, nullableString(req.Barcode), nullableString(req.Category),
	)
	if err != nil {
		log.Printf("Label_prints action %q failed: %v", req.Action, err)
		writeJSON(w, http.StatusInternalServerError, apiError{Error: "stored procedure failed; check dbo.Label_prints parameters and SQL Server logs"})
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"status":   "success",
		"action":   req.Action,
		"barcode":  req.Barcode,
		"category": req.Category,
	})
}

func nullableString(value string) any {
	if strings.TrimSpace(value) == "" {
		return nil
	}
	return value
}


func (a *app) transferImportRecords(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()

	rows, err := a.db.QueryContext(ctx, `SELECT TOP (30)
		[ProductID], [Description], [Wh], [Location], [Qty], [ImportDate]
		FROM [Inventory].[dbo].[Tbl_LabelTransfer_Prints]
		ORDER BY [ImportDate] DESC`)
	if err != nil {
		log.Printf("read transfer import records failed: %v", err)
		writeJSON(w, http.StatusInternalServerError, apiError{Error: "อ่านข้อมูลจาก Tbl_LabelTransfer_Prints ไม่สำเร็จ"})
		return
	}
	defer rows.Close()

	data := make([]map[string]any, 0, 30)
	for rows.Next() {
		var productID, description, wh, location, qty sql.NullString
		var importDate sql.NullTime
		if err := rows.Scan(&productID, &description, &wh, &location, &qty, &importDate); err != nil {
			log.Printf("scan transfer import record failed: %v", err)
			writeJSON(w, http.StatusInternalServerError, apiError{Error: "อ่านข้อมูลรายการไม่สำเร็จ"})
			return
		}
		data = append(data, map[string]any{
			"ProductID": productID.String,
			"Description": description.String,
			"Wh": wh.String,
			"Location": location.String,
			"Qty": qty.String,
			"ImportDate": func() any { if importDate.Valid { return importDate.Time }; return nil }(),
		})
	}
	if err := rows.Err(); err != nil {
		log.Printf("iterate transfer import records failed: %v", err)
		writeJSON(w, http.StatusInternalServerError, apiError{Error: "อ่านข้อมูลรายการไม่ครบ"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"count": len(data), "data": data})
}

func serveTransferImport(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/transfer-import" {
		http.NotFound(w, r)
		return
	}
	http.ServeFile(w, r, "transfer-import.html")
}

func serveIndex(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/" {
		http.NotFound(w, r)
		return
	}
	http.ServeFile(w, r, "index.html")
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(value); err != nil {
		log.Printf("write JSON response failed: %v", err)
	}
}

func securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("Referrer-Policy", "no-referrer")
		next.ServeHTTP(w, r)
	})
}

// manageTransferLabelPrintList handles the additional Label งานโอน category
// without changing the existing label-print-list handler or its allowlist.
func (a *app) manageTransferLabelPrintList(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	var req labelPrintListRequest
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, apiError{Error: "invalid JSON request body"})
		return
	}

	req.Action = strings.ToLower(strings.TrimSpace(req.Action))
	req.Barcode = strings.TrimSpace(req.Barcode)
	req.Category = strings.TrimSpace(req.Category)
	req.ProductID = strings.TrimSpace(req.ProductID)
	req.IDate = strings.TrimSpace(req.IDate)
	if req.Category != "Label งานโอน" {
		writeJSON(w, http.StatusBadRequest, apiError{Error: "category must be Label งานโอน"})
		return
	}
	if _, err := time.Parse("2006-01-02", req.IDate); err != nil {
		writeJSON(w, http.StatusBadRequest, apiError{Error: "iDate is required and must use YYYY-MM-DD"})
		return
	}
	switch req.Action {
	case "insert", "delete":
		if req.ProductID == "" {
			writeJSON(w, http.StatusBadRequest, apiError{Error: "productID is required"})
			return
		}
	case "clearcategory":
		// Clear only this import date.
	default:
		writeJSON(w, http.StatusBadRequest, apiError{Error: "action must be insert, delete, or clearCategory"})
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	action := req.Action
	if action == "clearcategory" {
		action = "delete"
	}
	_, err := a.db.ExecContext(ctx,
		"EXEC [dbo].[Label_prints] @Action = @p1, @Category = @p2, @IDate = @p3, @ProductID = @p4",
		action, req.Category, req.IDate, nullableString(req.ProductID),
	)
	if err != nil {
		log.Printf("Label งานโอน action %q failed: %v", req.Action, err)
		writeJSON(w, http.StatusInternalServerError, apiError{Error: "stored procedure failed; check dbo.Label_prints parameters and SQL Server logs"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"status": "success", "action": req.Action, "productID": req.ProductID, "category": req.Category, "iDate": req.IDate,
	})
}


// Import CSV/XLSX into Inventory.dbo.Tbl_LabelTransfer_Prints.
// XLSX parsing intentionally reads only the first worksheet.
type transferImportRow struct {
	ProductID string
	Description string
	Wh string
	Location string
	Qty string
}

func (a *app) importTransferLabels(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 25<<20)
	if err := r.ParseMultipartForm(25 << 20); err != nil {
		writeJSON(w, http.StatusBadRequest, apiError{Error: "file is required or exceeds 25 MB"})
		return
	}
	file, header, err := r.FormFile("file")
	if err != nil {
		writeJSON(w, http.StatusBadRequest, apiError{Error: "select a CSV or XLSX file"})
		return
	}
	defer file.Close()

	ext := strings.ToLower(filepath.Ext(header.Filename))
	var records [][]string
	switch ext {
	case ".csv":
		records, err = parseTransferCSV(file)
	case ".xlsx":
		records, err = parseTransferXLSX(file, header)
	default:
		err = errors.New("รองรับเฉพาะไฟล์ .csv และ .xlsx")
	}
	if err != nil {
		writeJSON(w, http.StatusBadRequest, apiError{Error: err.Error()})
		return
	}
	rows, err := mapTransferImportRows(records)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, apiError{Error: err.Error()})
		return
	}
	if len(rows) == 0 {
		writeJSON(w, http.StatusBadRequest, apiError{Error: "ไม่พบแถวข้อมูลสำหรับนำเข้า"})
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Minute)
	defer cancel()
	tx, err := a.db.BeginTx(ctx, nil)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, apiError{Error: "เริ่ม transaction ไม่สำเร็จ"})
		return
	}
	defer tx.Rollback()

	// Replace the previous import set atomically: if any insert fails,
	// the transaction rollback restores the old rows.
	if _, err := tx.ExecContext(ctx, `DELETE FROM [Inventory].[dbo].[Tbl_LabelTransfer_Prints]`); err != nil {
		log.Printf("clear transfer import records failed: %v", err)
		writeJSON(w, http.StatusInternalServerError, apiError{Error: "ลบข้อมูลเดิมก่อนนำเข้าไม่สำเร็จ"})
		return
	}

	importDate := time.Now()
	stmt, err := tx.PrepareContext(ctx, `INSERT INTO [Inventory].[dbo].[Tbl_LabelTransfer_Prints]
		([ProductID], [Description], [Wh], [Location], [Qty], [ImportDate])
		VALUES (@p1, @p2, @p3, @p4, @p5, @p6)`)
	if err != nil {
		log.Printf("prepare transfer import failed: %v", err)
		writeJSON(w, http.StatusInternalServerError, apiError{Error: "เตรียมคำสั่งบันทึกข้อมูลไม่สำเร็จ"})
		return
	}
	defer stmt.Close()
	for i, row := range rows {
		if _, err := stmt.ExecContext(ctx, row.ProductID, row.Description, row.Wh, row.Location, row.Qty, importDate); err != nil {
			log.Printf("transfer import row %d failed: %v", i+2, err)
			writeJSON(w, http.StatusInternalServerError, apiError{Error: fmt.Sprintf("บันทึกข้อมูลแถวที่ %d ไม่สำเร็จ", i+2)})
			return
		}
	}
	if err := tx.Commit(); err != nil {
		log.Printf("commit transfer import failed: %v", err)
		writeJSON(w, http.StatusInternalServerError, apiError{Error: "ยืนยันการนำเข้าข้อมูลไม่สำเร็จ"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"status":"success", "inserted":len(rows), "sheet":"first"})
}

func parseTransferCSV(src io.Reader) ([][]string, error) {
	reader := csv.NewReader(src)
	reader.FieldsPerRecord = -1
	reader.LazyQuotes = true
	reader.TrimLeadingSpace = true
	reader.ReuseRecord = false
	reader.Comma = ','
	records, err := reader.ReadAll()
	if err != nil { return nil, fmt.Errorf("อ่าน CSV ไม่สำเร็จ: %w", err) }
	if len(records) > 0 && len(records[0]) > 0 {
		records[0][0] = strings.TrimPrefix(records[0][0], "\ufeff")
	}
	return records, nil
}

type xlsxWorkbook struct { Sheets []struct { Name string `xml:"name,attr"`; RID string `xml:"id,attr"` } `xml:"sheets>sheet"` }
type xlsxRelationships struct { Items []struct { ID string `xml:"Id,attr"`; Target string `xml:"Target,attr"` } `xml:"Relationship"` }
type xlsxSharedStrings struct { Items []struct { Text string `xml:"t"`; Runs []struct { Text string `xml:"t"` } `xml:"r"` } `xml:"si"` }
type xlsxWorksheet struct { Rows []struct { Cells []struct { Ref string `xml:"r,attr"`; Type string `xml:"t,attr"`; Value string `xml:"v"`; Inline struct { Text string `xml:"t"`; Runs []struct { Text string `xml:"t"` } `xml:"r"` } `xml:"is"` } `xml:"c"` } `xml:"sheetData>row"` }

func parseTransferXLSX(src multipart.File, header *multipart.FileHeader) ([][]string, error) {
	data, err := io.ReadAll(src)
	if err != nil { return nil, fmt.Errorf("อ่านไฟล์ XLSX ไม่สำเร็จ: %w", err) }
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil { return nil, errors.New("ไฟล์ XLSX ไม่ถูกต้อง") }
	files := map[string]*zip.File{}
	for _, f := range zr.File { files[path.Clean(f.Name)] = f }
	readXML := func(name string, target any) error {
		f := files[path.Clean(name)]
		if f == nil { return fmt.Errorf("ไม่พบข้อมูลภายใน XLSX: %s", name) }
		rc, e := f.Open(); if e != nil { return e }; defer rc.Close()
		return xml.NewDecoder(rc).Decode(target)
	}
	var book xlsxWorkbook
	if err := readXML("xl/workbook.xml", &book); err != nil { return nil, err }
	if len(book.Sheets)==0 { return nil, errors.New("ไม่พบ Sheet ในไฟล์ XLSX") }
	var rels xlsxRelationships
	if err := readXML("xl/_rels/workbook.xml.rels", &rels); err != nil { return nil, err }
	target := ""
	for _, rel := range rels.Items { if rel.ID==book.Sheets[0].RID { target=rel.Target; break } }
	if target=="" { return nil, errors.New("ไม่พบตำแหน่ง Sheet แรก") }
	sheetPath := path.Clean(path.Join("xl", target))
	var shared xlsxSharedStrings
	sharedStrings := []string{}
	if files["xl/sharedStrings.xml"] != nil {
		if err := readXML("xl/sharedStrings.xml", &shared); err != nil { return nil, err }
		for _, item := range shared.Items {
			value:=item.Text; for _,run:=range item.Runs { value+=run.Text }; sharedStrings=append(sharedStrings,value)
		}
	}
	var sheet xlsxWorksheet
	if err := readXML(sheetPath, &sheet); err != nil { return nil, err }
	out:=make([][]string,0,len(sheet.Rows))
	for _, row := range sheet.Rows {
		values:=[]string{}
		for _, cell := range row.Cells {
			col:=xlsxColumnIndex(cell.Ref)
			for len(values)<=col { values=append(values,"") }
			value:=cell.Value
			switch cell.Type {
			case "s":
				if n,e:=strconv.Atoi(value); e==nil && n>=0 && n<len(sharedStrings) { value=sharedStrings[n] }
			case "inlineStr":
				value=cell.Inline.Text; for _,run:=range cell.Inline.Runs { value+=run.Text }
			}
			values[col]=value
		}
		out=append(out,values)
	}
	return out,nil
}

func xlsxColumnIndex(ref string) int {
	n:=0
	for _,r:=range ref { if r>='A' && r<='Z' { n=n*26+int(r-'A'+1) } else if r>='a' && r<='z' { n=n*26+int(r-'a'+1) } else { break } }
	if n==0 { return 0 }; return n-1
}

func mapTransferImportRows(records [][]string) ([]transferImportRow,error) {
	if len(records)<2 { return nil,errors.New("ไฟล์ต้องมีแถวหัวตารางและข้อมูลอย่างน้อย 1 แถว") }
	normalize:=func(s string) string {
		s=strings.TrimSpace(strings.TrimPrefix(s,"\ufeff"))
		s=strings.ToLower(s)
		replacer:=strings.NewReplacer(" ","","_","","-","")
		return replacer.Replace(s)
	}
	headers:=map[string]int{}
	for i,h:=range records[0] { headers[normalize(h)]=i }
	find:=func(names ...string) int { for _,name:=range names { if i,ok:=headers[normalize(name)]; ok { return i } }; return -1 }
	columns:=[]int{
		find("ProductID","ITEM","Product ID"),
		find("DESCRIPTION","Description"),
		find("STORE","Wh","Warehouse"),
		find("location","Location"),
		find("จำนวน","Qty","Quantity"),
	}
	for i,c:=range columns { if c<0 { return nil,fmt.Errorf("ไม่พบคอลัมน์ที่จำเป็น: %s",[]string{"ProductID / ITEM","Description","Wh / STORE","Location","Qty / จำนวน"}[i]) } }
	value:=func(row []string,index int) string { if index<0||index>=len(row) { return "" }; return strings.TrimSpace(row[index]) }
	out:=make([]transferImportRow,0,len(records)-1)
	for _,record:=range records[1:] {
		row:=transferImportRow{ProductID:value(record,columns[0]),Description:value(record,columns[1]),Wh:value(record,columns[2]),Location:value(record,columns[3]),Qty:value(record,columns[4])}
		if row.ProductID==""&&row.Description==""&&row.Wh==""&&row.Location==""&&row.Qty=="" { continue }
		if row.ProductID=="" { return nil,fmt.Errorf("พบแถวข้อมูลที่ไม่มี ProductID (แถวที่ %d)",len(out)+2) }
		out=append(out,row)
	}
	return out,nil
}
