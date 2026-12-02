package tui

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"charm.land/bubbles/v2/spinner"
	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/ClackStack/roost/internal/config"
	"github.com/ClackStack/roost/internal/store"
)

type wizardStep int

const (
	wizWelcome wizardStep = iota
	wizStorage
	wizCollections
	wizServer
	wizEmbeddings
	wizReview
	wizFinish
)

type switchToDashboardMsg struct {
	cfg *config.Config
	st  *store.Store
	tab dashTab
}

type wizardSavedConfigMsg struct {
	cfg *config.Config
	st  *store.Store
}

type wizardModel struct {
	ctx       context.Context
	cfgPath   string
	cfgExists bool
	loadErr   error
	indexFn   IndexFunc
	styles    styles
	width     int
	height    int

	step   wizardStep
	cfg    config.Config
	store  *store.Store
	errMsg string

	// Step 1: Storage
	dataDirInput  textinput.Model
	storageFocus  int // 0=input, 1=browse, 2=next
	storagePicker *folderPickerModel

	// Step 2: Collections
	colCursor int
	colEd     *collectionEditor

	// Step 3: Server
	srvPreset    int // 0=loopback, 1=proxy, 2=tls, 3=custom
	srvFocus     int
	srvListen    textinput.Model
	srvCert      textinput.Model
	srvKey       textinput.Model
	srvPlaintext bool

	// Step 4: Embeddings
	embFocus       int
	embEnabled     bool
	embEndpoint    textinput.Model
	embModel       textinput.Model
	embAPIKeyEnv   textinput.Model
	embBatch       textinput.Model
	embTimeout     textinput.Model
	embAllowPublic bool

	// Step 5: Review
	reviewTOML   string
	reviewScroll int

	// Step 6: Finish
	tokModal       *tokenCreator
	lastSecret     string
	lastRec        store.TokenRecord
	indexing       bool
	spin           spinner.Model
	indexReport    string
	showCommands   bool
	commandsScroll int
}

func newWizardModel(ctx context.Context, cfgPath string, seed *config.Config, exists bool, indexFn IndexFunc, st styles, width, height int) wizardModel {
	cfg := config.Default()
	if seed != nil {
		cfg = *seed.Clone()
	}

	iw := wizardWidth(width) - wizardFieldLabelWidth - 2
	input := func(placeholder, value string, width int) textinput.Model {
		ti := newTextInput(placeholder, value, width, st.isDark)
		ti.Prompt = ""
		return ti
	}
	sp := spinner.New(spinner.WithSpinner(spinner.MiniDot))

	srv := cfg.Server
	srvPreset := 3
	switch {
	case srv.TLSCert == "" && srv.Listen == "127.0.0.1:8484" && !srv.AllowPlaintext:
		srvPreset = 0
	case srv.TLSCert == "" && srv.Listen == "0.0.0.0:8484" && srv.AllowPlaintext:
		srvPreset = 1
	case srv.TLSCert != "" && srv.Listen == "0.0.0.0:8484" && !srv.AllowPlaintext:
		srvPreset = 2
	}

	endpoint := cfg.Embeddings.Endpoint
	if endpoint == "" {
		endpoint = "http://127.0.0.1:11434/v1/embeddings"
	}
	model := cfg.Embeddings.Model
	if model == "" {
		model = "nomic-embed-text"
	}

	m := wizardModel{
		ctx:            ctx,
		cfgPath:        cfgPath,
		cfgExists:      exists,
		indexFn:        indexFn,
		styles:         st.forWizard(),
		width:          width,
		height:         height,
		step:           wizWelcome,
		cfg:            cfg,
		dataDirInput:   input("./data", cfg.Storage.DataDir, iw),
		srvPreset:      srvPreset,
		srvListen:      input("127.0.0.1:8484", cfg.Server.Listen, iw),
		srvCert:        input("/etc/roost/cert.pem", cfg.Server.TLSCert, iw),
		srvKey:         input("/etc/roost/key.pem", cfg.Server.TLSKey, iw),
		srvPlaintext:   cfg.Server.AllowPlaintext,
		embEnabled:     cfg.Embeddings.Enabled,
		embEndpoint:    input("http://127.0.0.1:11434/v1/embeddings", endpoint, iw),
		embModel:       input("nomic-embed-text", model, iw),
		embAPIKeyEnv:   input("ROOST_EMBEDDINGS_KEY", cfg.Embeddings.APIKeyEnv, iw),
		embBatch:       input("32", strconv.Itoa(max(1, cfg.Embeddings.BatchSize)), 16),
		embTimeout:     input("1m0s", cfg.Embeddings.Timeout.Duration.String(), 16),
		embAllowPublic: cfg.Embeddings.AllowPublicEndpoint,
		spin:           sp,
	}
	if seed != nil {
		m.srvFocus = len(m.serverRows()) - 1
		m.embFocus = len(m.embRows()) - 1
	}
	return m
}

func (m *wizardModel) setSize(width, height int, st styles) {
	m.width = width
	m.height = height
	m.styles = st.forWizard()
	contentWidth := wizardWidth(width)
	iw := contentWidth - wizardFieldLabelWidth - 2
	for _, ti := range []*textinput.Model{
		&m.dataDirInput, &m.srvListen, &m.srvCert, &m.srvKey,
		&m.embEndpoint, &m.embModel, &m.embAPIKeyEnv,
	} {
		ti.SetWidth(iw)
		ti.SetStyles(textinput.DefaultStyles(st.isDark))
	}
	for _, ti := range []*textinput.Model{&m.embBatch, &m.embTimeout} {
		ti.SetStyles(textinput.DefaultStyles(st.isDark))
	}
	if m.storagePicker != nil {
		m.storagePicker.setSize(contentWidth, height, m.styles)
	}
	if m.colEd != nil {
		m.colEd.setSize(contentWidth, height, m.styles)
	}
	if m.tokModal != nil {
		m.tokModal.setSize(contentWidth, m.styles)
	}
}

func (m wizardModel) Update(msg tea.Msg) (wizardModel, tea.Cmd) {
	switch msg := msg.(type) {
	case spinner.TickMsg:
		if m.indexing {
			var cmd tea.Cmd
			m.spin, cmd = m.spin.Update(msg)
			return m, cmd
		}
		return m, nil
	case indexDoneMsg:
		m.indexing = false
		m.indexReport = formatIndexSummary(msg.stats, msg.err)
		if msg.err != nil && len(msg.stats) == 0 {
			m.errMsg = msg.err.Error()
		} else {
			m.errMsg = ""
		}
		return m, nil
	}

	switch m.step {
	case wizWelcome:
		return m.updateWelcome(msg)
	case wizStorage:
		return m.updateStorage(msg)
	case wizCollections:
		return m.updateCollections(msg)
	case wizServer:
		return m.updateServer(msg)
	case wizEmbeddings:
		return m.updateEmbeddings(msg)
	case wizReview:
		return m.updateReview(msg)
	case wizFinish:
		return m.updateFinish(msg)
	}
	return m, nil
}

func (m wizardModel) updateWelcome(msg tea.Msg) (wizardModel, tea.Cmd) {
	key, ok := msg.(tea.KeyPressMsg)
	if !ok {
		return m, nil
	}
	switch key.String() {
	case "q", "esc", "ctrl+c":
		return m, tea.Quit
	case "enter", "right", "n":
		m.step = wizStorage
		m.storageFocus = 0
		m.errMsg = ""
		return m, m.dataDirInput.Focus()
	}
	return m, nil
}

func (m wizardModel) updateStorage(msg tea.Msg) (wizardModel, tea.Cmd) {
	if m.storagePicker != nil {
		if res, ok := msg.(folderPickerDoneMsg); ok {
			m.storagePicker = nil
			if !res.canceled && res.path != "" {
				m.dataDirInput.SetValue(res.path)
				m.dataDirInput.CursorEnd()
				m.errMsg = ""
			}
			if m.storageFocus == 0 {
				return m, m.dataDirInput.Focus()
			}
			return m, nil
		}
		np, cmd := m.storagePicker.Update(msg)
		m.storagePicker = &np
		return m, cmd
	}

	key, ok := msg.(tea.KeyPressMsg)
	if !ok {
		var cmd tea.Cmd
		if m.storageFocus == 0 {
			m.dataDirInput, cmd = m.dataDirInput.Update(msg)
		}
		return m, cmd
	}

	switch key.String() {
	case "esc":
		m.step = wizWelcome
		m.dataDirInput.Blur()
		return m, nil
	case "ctrl+b":
		return m.openStoragePicker(), nil
	case "tab", "down":
		m.storageFocus = (m.storageFocus + 1) % 3
		return m, m.applyStorageFocus()
	case "shift+tab", "up":
		m.storageFocus = (m.storageFocus + 2) % 3
		return m, m.applyStorageFocus()
	case "enter":
		if m.storageFocus == 1 {
			return m.openStoragePicker(), nil
		}
		return m.commitStorage()
	case "space":
		if m.storageFocus == 1 {
			return m.openStoragePicker(), nil
		}
		if m.storageFocus == 2 {
			return m.commitStorage()
		}
	}
	if m.storageFocus == 0 {
		var cmd tea.Cmd
		m.dataDirInput, cmd = m.dataDirInput.Update(msg)
		m.errMsg = ""
		return m, cmd
	}
	return m, nil
}

func (m *wizardModel) applyStorageFocus() tea.Cmd {
	if m.storageFocus == 0 {
		return m.dataDirInput.Focus()
	}
	m.dataDirInput.Blur()
	return nil
}

func (m wizardModel) openStoragePicker() wizardModel {
	m.dataDirInput.Blur()
	p := newFolderPicker("Choose the data directory", m.dataDirInput.Value(), true, m.styles, wizardWidth(m.width), m.height)
	m.storagePicker = &p
	return m
}

func (m wizardModel) storagePath() string {
	raw := m.dataDirInput.Value()
	if raw == m.cfg.Storage.DataDir {
		return raw
	}
	return expandHome(strings.TrimSpace(raw))
}

func (m wizardModel) commitStorage() (wizardModel, tea.Cmd) {
	raw := m.storagePath()
	if raw == "" {
		m.errMsg = "storage.data_dir cannot be empty"
		return m, nil
	}
	abs, err := filepath.Abs(raw)
	if err != nil {
		m.errMsg = err.Error()
		return m, nil
	}
	if err := config.CheckDataDirOverlap(abs, m.cfg.Collections); err != nil {
		m.errMsg = err.Error()
		return m, nil
	}
	m.cfg.Storage.DataDir = abs
	m.dataDirInput.SetValue(abs)
	m.dataDirInput.Blur()
	m.errMsg = ""
	m.step = wizCollections
	return m, nil
}

func (m wizardModel) updateCollections(msg tea.Msg) (wizardModel, tea.Cmd) {
	if m.colEd != nil {
		switch res := msg.(type) {
		case collectionCanceledMsg:
			m.colEd = nil
			return m, nil
		case collectionSavedMsg:
			if res.editIndex >= 0 && res.editIndex < len(m.cfg.Collections) {
				m.cfg.Collections[res.editIndex] = res.col
				m.colCursor = res.editIndex
			} else {
				m.cfg.Collections = append(m.cfg.Collections, res.col)
				m.colCursor = len(m.cfg.Collections) - 1
			}
			m.colEd = nil
			m.errMsg = ""
			return m, nil
		}
		ed, cmd := m.colEd.Update(msg)
		m.colEd = &ed
		return m, cmd
	}

	key, ok := msg.(tea.KeyPressMsg)
	if !ok {
		return m, nil
	}
	switch key.String() {
	case "esc", "b":
		m.step = wizStorage
		m.storageFocus = 0
		m.errMsg = ""
		return m, m.dataDirInput.Focus()
	case "up", "k":
		if m.colCursor > 0 {
			m.colCursor--
		}
	case "down", "j":
		if m.colCursor < len(m.cfg.Collections)-1 {
			m.colCursor++
		}
	case "a":
		ed := newCollectionEditor(-1, config.Collection{}, m.cfg.Storage.DataDir, m.cfg.Collections, m.styles, wizardWidth(m.width), m.height)
		m.colEd = &ed
		m.errMsg = ""
		return m, ed.applyFocus()
	case "e":
		if len(m.cfg.Collections) > 0 && m.colCursor < len(m.cfg.Collections) {
			ed := newCollectionEditor(m.colCursor, m.cfg.Collections[m.colCursor], m.cfg.Storage.DataDir, m.cfg.Collections, m.styles, wizardWidth(m.width), m.height)
			m.colEd = &ed
			m.errMsg = ""
			return m, ed.applyFocus()
		}
	case "d", "delete":
		if len(m.cfg.Collections) > 0 && m.colCursor < len(m.cfg.Collections) {
			m.cfg.Collections = append(m.cfg.Collections[:m.colCursor], m.cfg.Collections[m.colCursor+1:]...)
			if m.colCursor >= len(m.cfg.Collections) && m.colCursor > 0 {
				m.colCursor--
			}
			m.errMsg = ""
		}
	case "enter", "n":
		if len(m.cfg.Collections) == 0 {
			ed := newCollectionEditor(-1, config.Collection{}, m.cfg.Storage.DataDir, m.cfg.Collections, m.styles, wizardWidth(m.width), m.height)
			m.colEd = &ed
			return m, ed.applyFocus()
		}
		if err := config.CheckDataDirOverlap(m.cfg.Storage.DataDir, m.cfg.Collections); err != nil {
			m.errMsg = err.Error()
			return m, nil
		}
		m.errMsg = ""
		m.step = wizServer
		return m, m.applyServerFocus()
	}
	return m, nil
}

func (m wizardModel) serverRows() []string {
	rows := []string{"preset:0", "preset:1", "preset:2", "preset:3"}
	if m.srvPreset == 2 || m.srvPreset == 3 {
		if m.srvPreset == 3 {
			rows = append(rows, "listen", "plaintext")
		}
		rows = append(rows, "cert", "key")
	}
	if m.srvPreset == 1 {
		rows = append(rows, "listen")
	}
	rows = append(rows, "next")
	return rows
}

func (m *wizardModel) applyServerFocus() tea.Cmd {
	rows := m.serverRows()
	if m.srvFocus >= len(rows) {
		m.srvFocus = len(rows) - 1
	}
	if m.srvFocus < 0 {
		m.srvFocus = 0
	}
	m.srvListen.Blur()
	m.srvCert.Blur()
	m.srvKey.Blur()
	switch rows[m.srvFocus] {
	case "listen":
		return m.srvListen.Focus()
	case "cert":
		return m.srvCert.Focus()
	case "key":
		return m.srvKey.Focus()
	}
	return nil
}

func (m *wizardModel) selectServerPreset(p int) {
	m.srvPreset = p
	switch p {
	case 0:
		m.srvListen.SetValue("127.0.0.1:8484")
		m.srvCert.SetValue("")
		m.srvKey.SetValue("")
		m.srvPlaintext = false
	case 1:
		m.srvListen.SetValue("0.0.0.0:8484")
		m.srvCert.SetValue("")
		m.srvKey.SetValue("")
		m.srvPlaintext = true
	case 2:
		if m.srvListen.Value() == "" || m.srvListen.Value() == "127.0.0.1:8484" {
			m.srvListen.SetValue("0.0.0.0:8484")
		}
		m.srvPlaintext = false
	case 3:
		// keep current values for custom editing
	}
}

func (m wizardModel) updateServer(msg tea.Msg) (wizardModel, tea.Cmd) {
	key, ok := msg.(tea.KeyPressMsg)
	if !ok {
		return m.updateServerInputs(msg)
	}
	rows := m.serverRows()
	cur := rows[m.srvFocus]
	switch key.String() {
	case "esc":
		m.step = wizCollections
		m.errMsg = ""
		m.srvListen.Blur()
		m.srvCert.Blur()
		m.srvKey.Blur()
		return m, nil
	case "tab", "down":
		m.srvFocus = (m.srvFocus + 1) % len(rows)
		return m, m.applyServerFocus()
	case "shift+tab", "up":
		m.srvFocus = (m.srvFocus + len(rows) - 1) % len(rows)
		return m, m.applyServerFocus()
	case "space":
		if strings.HasPrefix(cur, "preset:") {
			p, _ := strconv.Atoi(strings.TrimPrefix(cur, "preset:"))
			m.selectServerPreset(p)
			m.errMsg = ""
			return m, m.applyServerFocus()
		}
		if cur == "plaintext" {
			m.srvPlaintext = !m.srvPlaintext
			m.errMsg = ""
			return m, nil
		}
		if cur == "next" {
			return m.commitServer()
		}
	case "enter":
		if strings.HasPrefix(cur, "preset:") {
			p, _ := strconv.Atoi(strings.TrimPrefix(cur, "preset:"))
			m.selectServerPreset(p)
			m.errMsg = ""
			if p == 0 {
				return m.commitServer()
			}
			m.srvFocus++
			return m, m.applyServerFocus()
		}
		if cur == "plaintext" {
			m.srvPlaintext = !m.srvPlaintext
			m.errMsg = ""
			return m, nil
		}
		if cur == "next" {
			return m.commitServer()
		}
		m.srvFocus = (m.srvFocus + 1) % len(rows)
		return m, m.applyServerFocus()
	}
	return m.updateServerInputs(msg)
}

func (m wizardModel) updateServerInputs(msg tea.Msg) (wizardModel, tea.Cmd) {
	rows := m.serverRows()
	var cmd tea.Cmd
	switch rows[m.srvFocus] {
	case "listen":
		m.srvListen, cmd = m.srvListen.Update(msg)
	case "cert":
		m.srvCert, cmd = m.srvCert.Update(msg)
	case "key":
		m.srvKey, cmd = m.srvKey.Update(msg)
	}
	m.errMsg = ""
	return m, cmd
}

func (m wizardModel) commitServer() (wizardModel, tea.Cmd) {
	srv := config.Server{
		Listen:         strings.TrimSpace(m.srvListen.Value()),
		TLSCert:        strings.TrimSpace(m.srvCert.Value()),
		TLSKey:         strings.TrimSpace(m.srvKey.Value()),
		AllowPlaintext: m.srvPlaintext,
	}
	cand := m.cfg.Clone()
	cand.Server = srv
	if err := cand.Validate(); err != nil {
		m.errMsg = err.Error()
		return m, nil
	}
	m.cfg.Server = srv
	m.errMsg = ""
	m.srvListen.Blur()
	m.srvCert.Blur()
	m.srvKey.Blur()
	m.step = wizEmbeddings
	return m, m.applyEmbFocus()
}

func (m wizardModel) embRows() []string {
	if !m.embEnabled {
		return []string{"enabled", "next"}
	}
	return []string{"enabled", "endpoint", "model", "api_key_env", "batch", "timeout", "allow_public", "next"}
}

func (m *wizardModel) applyEmbFocus() tea.Cmd {
	rows := m.embRows()
	if m.embFocus >= len(rows) {
		m.embFocus = len(rows) - 1
	}
	if m.embFocus < 0 {
		m.embFocus = 0
	}
	for _, ti := range []*textinput.Model{&m.embEndpoint, &m.embModel, &m.embAPIKeyEnv, &m.embBatch, &m.embTimeout} {
		ti.Blur()
	}
	switch rows[m.embFocus] {
	case "endpoint":
		return m.embEndpoint.Focus()
	case "model":
		return m.embModel.Focus()
	case "api_key_env":
		return m.embAPIKeyEnv.Focus()
	case "batch":
		return m.embBatch.Focus()
	case "timeout":
		return m.embTimeout.Focus()
	}
	return nil
}

func (m wizardModel) updateEmbeddings(msg tea.Msg) (wizardModel, tea.Cmd) {
	key, ok := msg.(tea.KeyPressMsg)
	if !ok {
		return m.updateEmbInputs(msg)
	}
	rows := m.embRows()
	cur := rows[m.embFocus]
	switch key.String() {
	case "esc":
		m.step = wizServer
		m.errMsg = ""
		return m, m.applyServerFocus()
	case "tab", "down":
		m.embFocus = (m.embFocus + 1) % len(rows)
		return m, m.applyEmbFocus()
	case "shift+tab", "up":
		m.embFocus = (m.embFocus + len(rows) - 1) % len(rows)
		return m, m.applyEmbFocus()
	case "space":
		switch cur {
		case "enabled":
			m.embEnabled = !m.embEnabled
			m.errMsg = ""
			return m, m.applyEmbFocus()
		case "allow_public":
			m.embAllowPublic = !m.embAllowPublic
			m.errMsg = ""
			return m, nil
		case "next":
			return m.commitEmbeddings()
		}
	case "enter":
		switch cur {
		case "enabled":
			m.embEnabled = !m.embEnabled
			m.errMsg = ""
			return m, m.applyEmbFocus()
		case "allow_public":
			m.embAllowPublic = !m.embAllowPublic
			m.errMsg = ""
			return m, nil
		case "next":
			return m.commitEmbeddings()
		default:
			m.embFocus = (m.embFocus + 1) % len(rows)
			return m, m.applyEmbFocus()
		}
	}
	return m.updateEmbInputs(msg)
}

func (m wizardModel) updateEmbInputs(msg tea.Msg) (wizardModel, tea.Cmd) {
	rows := m.embRows()
	var cmd tea.Cmd
	switch rows[m.embFocus] {
	case "endpoint":
		m.embEndpoint, cmd = m.embEndpoint.Update(msg)
	case "model":
		m.embModel, cmd = m.embModel.Update(msg)
	case "api_key_env":
		m.embAPIKeyEnv, cmd = m.embAPIKeyEnv.Update(msg)
	case "batch":
		m.embBatch, cmd = m.embBatch.Update(msg)
	case "timeout":
		m.embTimeout, cmd = m.embTimeout.Update(msg)
	}
	m.errMsg = ""
	return m, cmd
}

func (m wizardModel) commitEmbeddings() (wizardModel, tea.Cmd) {
	emb := m.cfg.Embeddings
	emb.Enabled = m.embEnabled
	if m.embEnabled {
		batch, err := strconv.Atoi(strings.TrimSpace(m.embBatch.Value()))
		if err != nil {
			m.errMsg = "batch_size must be a whole number"
			return m, nil
		}
		timeout, err := time.ParseDuration(strings.TrimSpace(m.embTimeout.Value()))
		if err != nil {
			m.errMsg = "timeout must be a duration such as 60s"
			return m, nil
		}
		emb.Endpoint = strings.TrimSpace(m.embEndpoint.Value())
		emb.Model = strings.TrimSpace(m.embModel.Value())
		emb.APIKeyEnv = strings.TrimSpace(m.embAPIKeyEnv.Value())
		emb.BatchSize = batch
		emb.Timeout = config.Duration{Duration: timeout}
		emb.AllowPublicEndpoint = m.embAllowPublic
	}

	cand := m.cfg.Clone()
	cand.Embeddings = emb
	rendered, err := config.Render(cand)
	if err != nil {
		m.errMsg = err.Error()
		return m, nil
	}
	m.cfg.Embeddings = emb
	m.errMsg = ""
	m.reviewTOML = string(rendered)
	m.reviewScroll = 0
	m.step = wizReview
	return m, nil
}

func (m wizardModel) updateReview(msg tea.Msg) (wizardModel, tea.Cmd) {
	key, ok := msg.(tea.KeyPressMsg)
	if !ok {
		return m, nil
	}
	switch key.String() {
	case "esc", "b":
		m.step = wizEmbeddings
		m.errMsg = ""
		return m, m.applyEmbFocus()
	case "up", "down", "k", "j", "pgup", "pgdown":
		m.reviewScroll = m.reviewPreview().scroll(m.reviewScroll, key.String())
	case "enter", "s":
		if err := config.CheckDataDirOverlap(m.cfg.Storage.DataDir, m.cfg.Collections); err != nil {
			m.errMsg = err.Error()
			return m, nil
		}
		if err := config.Save(m.cfgPath, &m.cfg); err != nil {
			m.errMsg = err.Error()
			return m, nil
		}
		loaded, err := config.Load(m.cfgPath)
		if err != nil {
			m.errMsg = err.Error()
			return m, nil
		}
		if m.store != nil {
			m.store.Close()
			m.store = nil
		}
		st, err := store.Open(loaded.Storage.DataDir)
		if err != nil {
			m.errMsg = "saved config, but failed to open store: " + err.Error()
			return m, nil
		}
		m.cfg = *loaded
		m.store = st
		m.cfgExists = true
		m.errMsg = ""
		m.step = wizFinish
		return m, func() tea.Msg { return wizardSavedConfigMsg{cfg: loaded, st: st} }
	}
	return m, nil
}

func (m wizardModel) updateFinish(msg tea.Msg) (wizardModel, tea.Cmd) {
	if m.tokModal != nil {
		switch res := msg.(type) {
		case tokenCanceledMsg:
			m.tokModal = nil
			return m, nil
		case tokenDoneMsg:
			m.lastSecret = res.secret
			m.lastRec = res.rec
			m.tokModal = nil
			m.errMsg = ""
			return m, nil
		}
		tm, cmd := m.tokModal.Update(msg, m.ctx, m.store)
		m.tokModal = &tm
		return m, cmd
	}

	key, ok := msg.(tea.KeyPressMsg)
	if !ok {
		return m, nil
	}
	if m.showCommands {
		switch key.String() {
		case "esc", "c":
			m.showCommands = false
		case "q", "ctrl+c":
			return m, tea.Quit
		case "up", "down", "k", "j", "pgup", "pgdown":
			m.commandsScroll = m.commandsPreview().scroll(m.commandsScroll, key.String())
		}
		return m, nil
	}
	switch key.String() {
	case "c":
		m.showCommands = true
		m.commandsScroll = 0
	case "t":
		if m.store == nil {
			m.errMsg = "store is not open"
			return m, nil
		}
		tm := newTokenCreator("default", m.cfg.CollectionNames(), m.styles, wizardWidth(m.width))
		m.tokModal = &tm
		return m, tm.applyFocus()
	case "i":
		if m.indexing || m.store == nil {
			return m, nil
		}
		m.indexing = true
		m.errMsg = ""
		m.indexReport = ""
		return m, tea.Batch(m.spin.Tick, runIndexCmd(m.ctx, m.indexFn, &m.cfg, m.store))
	case "d", "e":
		if m.indexing || m.store == nil {
			return m, nil
		}
		targetTab := tabCollections
		if key.String() == "e" {
			targetTab = tabExplore
		}
		cfgCopy := m.cfg.Clone()
		st := m.store
		return m, func() tea.Msg { return switchToDashboardMsg{cfg: cfgCopy, st: st, tab: targetTab} }
	case "q", "esc", "ctrl+c":
		return m, tea.Quit
	}
	return m, nil
}

func (m wizardModel) View() string {
	switch m.step {
	case wizWelcome:
		return m.viewWelcome()
	case wizStorage:
		return m.viewStorage()
	case wizCollections:
		return m.viewCollections()
	case wizServer:
		return m.viewServer()
	case wizEmbeddings:
		return m.viewEmbeddings()
	case wizReview:
		return m.viewReview()
	case wizFinish:
		return m.viewFinish()
	}
	return ""
}

const wizardFieldLabelWidth = 18

func wizardWidth(width int) int {
	return min(88, width-2)
}

func (m wizardModel) screen(title, body, errMsg string, actions ...string) string {
	width := wizardWidth(m.width)
	brand := m.styles.title.Render("Roost Setup Wizard")
	step := m.styles.badge.Render(fmt.Sprintf("Step %d of %d", m.step+1, wizFinish+1))
	header := brand + strings.Repeat(" ", width-lipgloss.Width(brand)-lipgloss.Width(step)) + step
	if errMsg != "" {
		body += "\n\n" + m.styles.err.Render("Error: "+errMsg)
	}
	gap := "\n\n"
	if m.height <= 20 {
		gap = "\n"
	}
	view := header + "\n" + m.styles.headerRule.Render(strings.Repeat("─", width)) + gap +
		m.styles.label.Render(title) + "\n" + ansi.Wrap(body, width, "") + "\n\n" +
		m.styles.wizardKeys(width, actions...)
	return lipgloss.NewStyle().PaddingLeft(2).Render(view)
}

func (m wizardModel) field(focused bool, label string, input textinput.Model) string {
	return wizardFocus(m.styles, focused) + m.styles.label.Render(label) +
		strings.Repeat(" ", wizardFieldLabelWidth-ansi.StringWidth(label)) + input.View()
}

func (m wizardModel) action(focused bool, label string) string {
	button := "[ " + label + " ]"
	if focused {
		button = m.styles.selected.Render(button)
	}
	return wizardFocus(m.styles, focused) + button
}

func (m wizardModel) viewWelcome() string {
	var b strings.Builder
	b.WriteString("Choose the folders Roost will index and how your AI tools will connect. Roost makes no outbound calls by default.\n\n")
	b.WriteString(m.styles.label.Render("Config file") + "\n" + m.cfgPath)
	switch {
	case m.loadErr != nil:
		b.WriteString("\n\n" + m.styles.warn.Render("Could not load existing settings.") + "\n" + m.loadErr.Error())
		b.WriteString("\nThe wizard starts with defaults. Your file is unchanged until you save.")
	case m.cfgExists:
		b.WriteString("\n\nLoaded existing settings. Your file is unchanged until you save.")
	}
	return m.screen("Welcome", b.String(), "", "Enter Begin setup", "Esc Quit")
}

func (m wizardModel) viewStorage() string {
	if m.storagePicker != nil {
		return m.viewFolderPicker(m.storagePicker)
	}
	var b strings.Builder
	b.WriteString("Choose where Roost keeps its index, tokens, and audit log.\n\n")
	b.WriteString(m.field(m.storageFocus == 0, "Data directory", m.dataDirInput) + "\n")
	if raw := m.storagePath(); raw != "" {
		dbPath := filepath.Join(raw, "roost.db")
		_, err := os.Stat(dbPath)
		switch {
		case err == nil:
			b.WriteString("  " + m.styles.ok.Render("Existing database found: roost.db") + "\n")
		case os.IsNotExist(err):
			b.WriteString("  Will create roost.db when you save.\n")
		default:
			b.WriteString("  " + m.styles.warn.Render("Cannot check database: "+err.Error()) + "\n")
		}
	}
	b.WriteString("\n" + m.action(m.storageFocus == 1, "Browse folders") + "\n")
	b.WriteString(m.action(m.storageFocus == 2, "Continue") + "\n\n")
	b.WriteString(m.styles.warn.Render("The index stores document text in plaintext.") + "\n")
	b.WriteString("Keep this directory outside your document folders.")

	enter := "Enter Continue"
	if m.storageFocus == 1 {
		enter = "Enter Browse"
	}
	return m.screen("Storage", b.String(), m.errMsg, enter, "Ctrl+B Browse folders", "Tab/↑/↓ Move", "Esc Back")
}

func (m wizardModel) viewCollections() string {
	if ed := m.colEd; ed != nil {
		if ed.picker != nil {
			return m.viewFolderPicker(ed.picker)
		}
		return m.screen(ed.heading(), ed.fields(true), ed.err, "Ctrl+S Save collection", "Ctrl+B Browse folders", "Tab/↑/↓ Move", "Esc Cancel")
	}
	body := "Add folders to index. Tokens grant access by collection.\n\n"
	total := len(m.cfg.Collections)
	if total == 0 {
		return m.screen("Collections", body+"No collections yet. Add your first document folder.", m.errMsg,
			"Enter/a Add folder", "Esc Back")
	}
	var b strings.Builder
	b.WriteString(body)
	start, end := wizardListWindow(total, m.colCursor, m.height-11)
	for i := start; i < end; i++ {
		c := m.cfg.Collections[i]
		line := fmt.Sprintf("%-18s  %s", c.Name, c.Path)
		if len(c.Exclude) > 0 {
			line += fmt.Sprintf("  (exclude: %s)", joinExcludes(c.Exclude))
		}
		line = ansi.Truncate(line, wizardWidth(m.width)-2, "…")
		if i == m.colCursor {
			line = m.styles.selected.Render(line)
		}
		b.WriteString(wizardFocus(m.styles, i == m.colCursor) + line + "\n")
	}
	if end-start < total {
		fmt.Fprintf(&b, "Showing %d–%d of %d collections", start+1, end, total)
	}
	return m.screen("Collections", strings.TrimRight(b.String(), "\n"), m.errMsg,
		"Enter Continue", "a Add", "e Edit", "d Remove", "↑/↓ Move", "Esc Back")
}

func wizardListWindow(total, cursor, rows int) (start, end int) {
	rows = max(1, rows)
	start = min(max(0, cursor-rows+1), max(0, total-rows))
	return start, min(total, start+rows)
}

func (m wizardModel) viewFolderPicker(picker *folderPickerModel) string {
	body, actions := picker.contents()
	return m.screen(picker.title, body, "", actions...)
}

func (m wizardModel) viewServer() string {
	var b strings.Builder
	b.WriteString("Choose how HTTP clients connect to Roost.\n\n")
	cur := m.serverRows()[m.srvFocus]
	presets := [...]string{
		"This machine only (127.0.0.1:8484)",
		"Behind a reverse proxy (HTTP to Roost)",
		"Direct HTTPS (0.0.0.0:8484, certificate and key)",
		"Custom address and TLS settings",
	}
	for i, preset := range presets {
		mark := "( )"
		if m.srvPreset == i {
			mark = "(*)"
		}
		b.WriteString(wizardFocus(m.styles, cur == fmt.Sprintf("preset:%d", i)) + mark + " " + preset + "\n")
	}
	b.WriteString("\n")

	if m.srvPreset == 1 || m.srvPreset == 3 {
		b.WriteString(m.field(cur == "listen", "Listen address", m.srvListen) + "\n")
	}
	if m.srvPreset == 3 {
		b.WriteString(m.toggle(cur == "plaintext", m.srvPlaintext, "Allow plaintext on the network") + "\n")
	}
	if m.srvPreset == 2 || m.srvPreset == 3 {
		b.WriteString(m.field(cur == "cert", "Certificate file", m.srvCert) + "\n")
		b.WriteString(m.field(cur == "key", "Private key file", m.srvKey) + "\n")
	}
	b.WriteString(m.action(cur == "next", "Continue") + "\n\n")
	b.WriteString("Use plaintext on the network only behind a TLS proxy.")

	actions := []string{"Enter Next field"}
	switch {
	case cur == "preset:0":
		actions = []string{"Enter Continue", "Space Select"}
	case strings.HasPrefix(cur, "preset:"):
		actions = []string{"Enter/Space Select"}
	case cur == "plaintext":
		actions = []string{"Enter/Space Toggle"}
	case cur == "next":
		actions = []string{"Enter Continue"}
	}
	return m.screen("Server", b.String(), m.errMsg, append(actions, "Tab/↑/↓ Move", "Esc Back")...)
}

func (m wizardModel) toggle(focused, on bool, label string) string {
	box := "[ ]"
	if on {
		box = "[x]"
	}
	return wizardFocus(m.styles, focused) + box + " " + label
}

func (m wizardModel) viewEmbeddings() string {
	var b strings.Builder
	b.WriteString("Add semantic search. Leave off for keyword search only.\n")
	b.WriteString(m.styles.warn.Render("When enabled, Roost sends document text to the endpoint.") + "\n\n")

	cur := m.embRows()[m.embFocus]
	b.WriteString(m.toggle(cur == "enabled", m.embEnabled, "Enable embeddings") + "\n")
	if m.embEnabled {
		b.WriteString(m.field(cur == "endpoint", "Endpoint", m.embEndpoint) + "\n")
		b.WriteString(m.field(cur == "model", "Model", m.embModel) + "\n")
		b.WriteString(m.field(cur == "api_key_env", "API key env var", m.embAPIKeyEnv) + "\n")
		b.WriteString(m.field(cur == "batch", "Batch size", m.embBatch) + "\n")
		b.WriteString(m.field(cur == "timeout", "Timeout", m.embTimeout) + "\n")
		b.WriteString(m.toggle(cur == "allow_public", m.embAllowPublic, "Allow a public endpoint") + "\n")
	}
	b.WriteString(m.action(cur == "next", "Review settings"))

	enter := "Enter Next field"
	switch cur {
	case "next":
		enter = "Enter Review settings"
	case "enabled", "allow_public":
		enter = "Enter/Space Toggle"
	}
	return m.screen("Embeddings (optional)", b.String(), m.errMsg, enter, "Tab/↑/↓ Move", "Esc Back")
}

func (m wizardModel) reviewPreview() wizardPreview {
	intro := m.styles.label.Render("Config file") + "\n" + m.cfgPath
	if m.cfgExists {
		intro += "\n" + m.styles.warn.Render("Saving replaces the existing config file.")
	}
	return m.preview("Review settings", intro, m.reviewTOML, m.errMsg, "Enter/s Save config", "↑/↓/PgUp/PgDn Scroll", "Esc Back")
}

func (m wizardModel) viewReview() string {
	return m.reviewPreview().view(m, m.reviewScroll)
}

func (m wizardModel) commandsPreview() wizardPreview {
	return m.preview("Client commands", "Long lines wrap for display.", clientSnippets(&m.cfg, m.cfgPath, m.lastSecret), "",
		"Esc Back to finish", "↑/↓/PgUp/PgDn Scroll", "q Quit")
}

type wizardPreview struct {
	title, intro, errMsg string
	actions, lines       []string
	rows                 int
}

func (m wizardModel) preview(title, intro, code, errMsg string, actions ...string) wizardPreview {
	width := wizardWidth(m.width) - m.styles.codeBox.GetHorizontalPadding()
	lines := strings.Split(ansi.Hardwrap(strings.TrimRight(code, "\n"), width, true), "\n")
	chrome := m.screen(title, intro+"\n\nRows", errMsg, actions...)
	return wizardPreview{title, intro, errMsg, actions, lines, max(1, m.height-lipgloss.Height(chrome)-1)}
}

func (p wizardPreview) maxScroll() int { return max(0, len(p.lines)-p.rows) }

func (p wizardPreview) scroll(offset int, key string) int {
	offset = min(offset, p.maxScroll())
	switch key {
	case "up", "k":
		offset--
	case "down", "j":
		offset++
	case "pgup":
		offset -= p.rows
	case "pgdown":
		offset += p.rows
	}
	return min(max(0, offset), p.maxScroll())
}

func (p wizardPreview) view(m wizardModel, offset int) string {
	start := min(offset, p.maxScroll())
	end := min(len(p.lines), start+p.rows)
	code := m.styles.codeBox.Render(strings.Join(p.lines[start:end], "\n"))
	rows := fmt.Sprintf("Rows %d–%d of %d", start+1, end, len(p.lines))
	return m.screen(p.title, p.intro+"\n\n"+code+"\n"+rows, p.errMsg, p.actions...)
}

func (m wizardModel) viewFinish() string {
	if m.showCommands {
		return m.commandsPreview().view(m, m.commandsScroll)
	}
	if tm := m.tokModal; tm != nil {
		rows := max(1, (m.height-16)/2)
		return m.screen("Create an API token", tm.fields(rows), tm.err,
			"Enter Select", "Tab/↑/↓ Move", "Space Toggle", "←/→ Lifetime", "Esc Cancel")
	}

	var b strings.Builder
	b.WriteString("Config saved. The search index is ready for documents.\n\n")

	if m.lastSecret != "" {
		b.WriteString(fmt.Sprintf("Token %q created (ID %s).\n", m.lastRec.Name, m.lastRec.ID))
		b.WriteString(m.styles.warn.Render("Copy this token now. Roost can't show it again.") + "\n")
		b.WriteString(m.styles.secretBox.Render(m.lastSecret) + "\n\n")
	} else {
		b.WriteString("Create an API token to connect your AI tools.\n\n")
	}

	actions := []string{"t Create token", "i Index documents", "e Test search", "c Client commands", "d Open configurator", "q Quit"}
	if m.indexing {
		b.WriteString(m.spin.View() + " Indexing documents…")
		actions = []string{"t Create token", "c Client commands", "q Quit"}
	} else if m.indexReport != "" {
		b.WriteString(m.styles.ok.Render(m.indexReport))
	} else {
		b.WriteString("Index your folders, then run a test search.")
	}
	return m.screen("Setup complete", b.String(), m.errMsg, actions...)
}
