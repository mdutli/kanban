package main

import (
    "encoding/json"
    "html/template"
    "log"
    "net/http"
    "os"
    "path/filepath"
    "regexp"
    "sort"
    "strconv"
    "strings"
)

// Parse all html templates in the root directory
var templates = template.Must(template.ParseGlob("*.html"))

// ===== Kanban models and storage =====

type Story struct {
    ID          int    `json:"id"`
    Title       string `json:"title"`
    Description string `json:"description"`
    Status      string `json:"status"` // todo | doing | done
}

type Board struct {
    Name    string  `json:"name"`
    NextID  int     `json:"nextId"`
    Stories []Story `json:"stories"`
}

func boardDir() string { return filepath.Join("data", "boards") }
func boardFilePath(name string) string { return filepath.Join(boardDir(), name+".json") }

func listBoardNames() ([]string, error) {
    entries, err := os.ReadDir(boardDir())
    if err != nil {
        if os.IsNotExist(err) { return []string{}, nil }
        return nil, err
    }
    var names []string
    for _, e := range entries {
        if e.IsDir() { continue }
        n := e.Name()
        if strings.HasSuffix(n, ".json") {
            names = append(names, strings.TrimSuffix(n, ".json"))
        }
    }
    sort.Strings(names)
    return names, nil
}

func loadBoard(name string) (*Board, error) {
    b := &Board{Name: name, NextID: 1}
    data, err := os.ReadFile(boardFilePath(name))
    if err != nil { return b, err }
    if err := json.Unmarshal(data, b); err != nil { return nil, err }
    if b.Name == "" { b.Name = name }
    if b.NextID == 0 { b.NextID = 1 }
    return b, nil
}

func saveBoard(b *Board) error {
    if err := os.MkdirAll(boardDir(), 0755); err != nil { return err }
    data, err := json.MarshalIndent(b, "", "  ")
    if err != nil { return err }
    return os.WriteFile(boardFilePath(b.Name), data, 0644)
}

func ensureBoard(name string) (*Board, error) {
    b, err := loadBoard(name)
    if err != nil {
        if os.IsNotExist(err) {
            nb := &Board{Name: name, NextID: 1}
            if err := saveBoard(nb); err != nil { return nil, err }
            return nb, nil
        }
        return nil, err
    }
    return b, nil
}

// ===== Kanban handlers =====

func rootHandler(w http.ResponseWriter, r *http.Request) {
    if r.URL.Path == "/" {
        http.Redirect(w, r, "/boards", http.StatusFound)
        return
    }
    http.NotFound(w, r)
}

func boardsListHandler(w http.ResponseWriter, r *http.Request) {
    switch r.Method {
    case http.MethodGet:
        names, err := listBoardNames()
        if err != nil { http.Error(w, err.Error(), http.StatusInternalServerError); return }
        data := struct{ Names []string }{Names: names}
        if err := templates.ExecuteTemplate(w, "boards.html", data); err != nil {
            http.Error(w, err.Error(), http.StatusInternalServerError)
        }
    case http.MethodPost:
        if err := r.ParseForm(); err != nil { http.Error(w, "invalid form", http.StatusBadRequest); return }
        raw := strings.TrimSpace(r.FormValue("name"))
        if raw == "" { http.Error(w, "name required", http.StatusBadRequest); return }
        if !regexpValidName.MatchString(raw) { http.Error(w, "invalid board name", http.StatusBadRequest); return }
        if _, err := ensureBoard(raw); err != nil { http.Error(w, err.Error(), http.StatusInternalServerError); return }
        http.Redirect(w, r, "/boards/"+raw, http.StatusFound)
    default:
        w.WriteHeader(http.StatusMethodNotAllowed)
    }
}

var validNamePattern = "^[A-Za-z0-9_-]+$"
var regexpValidName = regexp.MustCompile(validNamePattern)

type boardViewData struct {
    Board *Board
    Todos []Story
    Doing []Story
    Done  []Story
}

func boardsRouter(w http.ResponseWriter, r *http.Request) {
    path := strings.TrimPrefix(r.URL.Path, "/boards/")
    if path == "" { http.NotFound(w, r); return }
    parts := strings.Split(path, "/")
    name := parts[0]
    if name == "" { http.NotFound(w, r); return }

    switch {
    case len(parts) == 1 && r.Method == http.MethodGet:
        b, err := ensureBoard(name)
        if err != nil { http.Error(w, err.Error(), http.StatusInternalServerError); return }
        var todos, doing, done []Story
        for _, s := range b.Stories {
            switch s.Status {
            case "doing":
                doing = append(doing, s)
            case "done":
                done = append(done, s)
            default:
                todos = append(todos, s)
            }
        }
        data := boardViewData{Board: b, Todos: todos, Doing: doing, Done: done}
        if err := templates.ExecuteTemplate(w, "board.html", data); err != nil {
            http.Error(w, err.Error(), http.StatusInternalServerError)
        }
        return

    case len(parts) == 2 && parts[1] == "stories" && r.Method == http.MethodPost:
        if err := r.ParseForm(); err != nil { http.Error(w, "invalid form", http.StatusBadRequest); return }
        title := strings.TrimSpace(r.FormValue("title"))
        desc := strings.TrimSpace(r.FormValue("description"))
        if title == "" { http.Error(w, "title required", http.StatusBadRequest); return }
        b, err := ensureBoard(name)
        if err != nil { http.Error(w, err.Error(), http.StatusInternalServerError); return }
        id := b.NextID
        b.NextID++
        b.Stories = append(b.Stories, Story{ID: id, Title: title, Description: desc, Status: "todo"})
        if err := saveBoard(b); err != nil { http.Error(w, err.Error(), http.StatusInternalServerError); return }
        http.Redirect(w, r, "/boards/"+name, http.StatusFound)
        return

    case len(parts) == 4 && parts[1] == "stories" && parts[3] == "move" && r.Method == http.MethodPost:
        if err := r.ParseForm(); err != nil { http.Error(w, "invalid form", http.StatusBadRequest); return }
        id, err := strconv.Atoi(parts[2])
        if err != nil { http.Error(w, "invalid story id", http.StatusBadRequest); return }
        status := r.FormValue("status")
        switch status { case "todo", "doing", "done": default: http.Error(w, "invalid status", http.StatusBadRequest); return }
        b, err := ensureBoard(name)
        if err != nil { http.Error(w, err.Error(), http.StatusInternalServerError); return }
        found := false
        for i := range b.Stories {
            if b.Stories[i].ID == id { b.Stories[i].Status = status; found = true; break }
        }
        if !found { http.Error(w, "story not found", http.StatusNotFound); return }
        if err := saveBoard(b); err != nil { http.Error(w, err.Error(), http.StatusInternalServerError); return }
        http.Redirect(w, r, "/boards/"+name, http.StatusFound)
        return
    }

    http.NotFound(w, r)
}

func main() {
    http.HandleFunc("/boards", boardsListHandler)
    http.HandleFunc("/boards/", boardsRouter)
    http.HandleFunc("/", rootHandler)
    log.Fatal(http.ListenAndServe(":8080", nil))
}
