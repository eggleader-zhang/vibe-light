package agent

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/klauspost/compress/zstd"
	"home-hub-cloud/agent/internal/model"
)

const dshPollInterval = 500 * time.Millisecond

type dshWatcher struct {
	dir     string
	publish func(dshUpdate)
	logs    map[string]*dshLog
	decoder *zstd.Decoder
}

type dshUpdate struct {
	agent      model.Agent
	at         time.Time
	activityAt time.Time
}

type dshLog struct {
	info    os.FileInfo
	offset  int64
	session dshSession
}

func (w *dshWatcher) run(ctx context.Context, interval time.Duration) {
	defer w.close()
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for ctx.Err() == nil {
		w.scan(ctx, time.Now())
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func (w *dshWatcher) close() {
	if w.decoder != nil {
		w.decoder.Close()
	}
}

// scan 只扫描会话目录所需的三层，并为首次遇到的旧文件记录修改时间和大小。
func (w *dshWatcher) scan(ctx context.Context, now time.Time) {
	initial := w.logs == nil
	logs := make(map[string]*dshLog, len(w.logs))
	projects, _ := os.ReadDir(w.dir)
	for _, project := range projects {
		if ctx.Err() != nil {
			return
		}
		if !project.IsDir() {
			continue
		}
		projectDir := filepath.Join(w.dir, project.Name())
		sessions, _ := os.ReadDir(projectDir)
		for _, session := range sessions {
			if ctx.Err() != nil {
				return
			}
			if !session.IsDir() || !strings.HasPrefix(session.Name(), "session-") {
				continue
			}
			sessionDir := filepath.Join(projectDir, session.Name())
			files, _ := os.ReadDir(sessionDir)
			for _, file := range files {
				if ctx.Err() != nil {
					return
				}
				name, compressed := strings.CutSuffix(file.Name(), ".zstd")
				matches, _ := filepath.Match("session.*.jsonl", name)
				if !matches || !file.Type().IsRegular() {
					continue
				}
				info, err := file.Info()
				if err != nil {
					continue
				}
				path := filepath.Join(sessionDir, file.Name())
				log := w.logs[path]
				if log == nil {
					log = &dshLog{}
					if initial && now.Sub(info.ModTime()) > idleTimeout {
						log.info = info
					}
				}
				logs[path] = log
				if log.info != nil && info.Size() == log.info.Size() && info.ModTime().Equal(log.info.ModTime()) {
					continue
				}
				w.readLog(ctx, path, log, compressed)
			}
		}
	}
	w.logs = logs
}

func (w *dshWatcher) readLog(ctx context.Context, path string, log *dshLog, compressed bool) {
	file, err := os.Open(path)
	if err != nil {
		return
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() {
		return
	}
	if log.info != nil && (info.Size() <= log.info.Size() || !os.SameFile(log.info, info)) {
		log.offset = 0
	}
	log.info = info

	if compressed && w.decoder == nil {
		decoder, err := zstd.NewReader(nil, zstd.WithDecoderConcurrency(1))
		if err != nil {
			return
		}
		w.decoder = decoder
	}
	changed := false
	var activityAt time.Time
	fallbackID := filepath.Base(filepath.Dir(path))
	apply := func(event dshEvent) {
		accepted, activeAt := log.session.apply(event, fallbackID, info.ModTime())
		if accepted {
			changed = true
			if activeAt.After(activityAt) {
				activityAt = activeAt
			}
		}
	}
	read := func() error {
		if compressed {
			return log.readFrames(ctx, file, info.Size(), w.decoder, apply)
		}
		reader := io.NewSectionReader(file, log.offset, info.Size()-log.offset)
		_, err := readDSHLines(ctx, reader, nil, func(event dshEvent, n int) {
			log.offset += int64(n)
			apply(event)
		})
		return err
	}
	start := log.offset
	if err := read(); err != nil && !errors.Is(err, io.EOF) && !errors.Is(err, io.ErrUnexpectedEOF) && start > 0 && ctx.Err() == nil {
		log.offset = 0
		_ = read()
	}
	entry := &log.session
	if changed && ctx.Err() == nil && !entry.ignored && entry.agent.SessionID != "" {
		at := entry.lastEvent
		if at.IsZero() {
			at = info.ModTime()
		}
		w.publish(dshUpdate{agent: entry.agent, at: at, activityAt: activityAt})
	}
}

// readFrames 逐帧校验压缩内容。跨帧的半行暂存在本次读取中，补齐换行后才提交偏移。
func (log *dshLog) readFrames(ctx context.Context, file *os.File, size int64, decoder *zstd.Decoder, apply func(dshEvent)) error {
	var tail []byte
	var events []dshEvent
	for start := log.offset; start < size; {
		end, skippable, err := dshFrameEnd(ctx, file, start, size)
		if err != nil {
			return err
		}
		if !skippable {
			if err := decoder.Reset(io.NewSectionReader(file, start, end-start)); err != nil {
				return err
			}
			tail, err = readDSHLines(ctx, decoder, tail, func(event dshEvent, _ int) {
				if event.Type != "" {
					events = append(events, event)
				}
			})
			if err != nil {
				return err
			}
		}
		if len(tail) == 0 {
			for _, event := range events {
				if err := ctx.Err(); err != nil {
					return err
				}
				apply(event)
			}
			clear(events)
			events = events[:0]
			log.offset = end
		}
		start = end
	}
	return nil
}

// dshFrameEnd 通过帧头、块头和校验和长度确定边界，解码器的预读不会影响偏移。
func dshFrameEnd(ctx context.Context, file io.ReaderAt, start, size int64) (int64, bool, error) {
	if err := ctx.Err(); err != nil {
		return 0, false, err
	}
	// 四字节魔数加最长十四字节帧头。
	var buf [18]byte
	headerBytes := buf[:min(int64(len(buf)), size-start)]
	if _, err := file.ReadAt(headerBytes, start); err != nil {
		return 0, false, err
	}
	var header zstd.Header
	if err := header.Decode(headerBytes); err != nil {
		return 0, false, err
	}
	pos := start + int64(header.HeaderSize)
	if header.Skippable {
		if int64(header.SkippableSize) > size-pos {
			return 0, false, io.ErrUnexpectedEOF
		}
		return pos + int64(header.SkippableSize), true, nil
	}
	for {
		if err := ctx.Err(); err != nil {
			return 0, false, err
		}
		if size-pos < 3 {
			return 0, false, io.ErrUnexpectedEOF
		}
		if _, err := file.ReadAt(buf[:3], pos); err != nil {
			return 0, false, err
		}
		block := uint32(buf[0]) | uint32(buf[1])<<8 | uint32(buf[2])<<16
		length := int64(block >> 3)
		if length > 128<<10 {
			return 0, false, zstd.ErrUnexpectedBlockSize
		}
		switch (block >> 1) & 3 {
		case 1:
			length = 1 // 游程编码块只存储一个字节。
		case 3:
			return 0, false, zstd.ErrReservedBlockType
		}
		pos += 3
		if length > size-pos {
			return 0, false, io.ErrUnexpectedEOF
		}
		pos += length
		if block&1 != 0 {
			break
		}
	}
	if header.HasCheckSum {
		if size-pos < 4 {
			return 0, false, io.ErrUnexpectedEOF
		}
		pos += 4
	}
	return pos, false, nil
}

// readDSHLines 只提交有换行的 JSON 对象，原始行只在本次读取期间使用。
func readDSHLines(ctx context.Context, input io.Reader, tail []byte, apply func(dshEvent, int)) ([]byte, error) {
	reader := bufio.NewReader(input)
	for ctx.Err() == nil {
		fragment, err := reader.ReadSlice('\n')
		switch err {
		case bufio.ErrBufferFull:
			tail = append(tail, fragment...)
			continue
		case io.EOF:
			return append(tail, fragment...), nil
		case nil:
		default:
			return nil, err
		}
		line := fragment
		if len(tail) != 0 {
			line = append(tail, fragment...)
			tail = nil
		}
		var event dshEvent
		if trimmed := bytes.TrimSpace(line); len(trimmed) != 0 {
			// 其他事件可为同名字段使用不同类型，有效的 JSON 对象仍可继续读取。
			var fieldError *json.UnmarshalTypeError
			if err := json.Unmarshal(trimmed, &event); trimmed[0] != '{' || err != nil && !errors.As(err, &fieldError) {
				if _, err := reader.Peek(1); err != nil {
					if errors.Is(err, io.EOF) {
						return nil, io.ErrUnexpectedEOF
					}
					return nil, err
				}
				return nil, errors.New("dsh 会话事件行无效")
			}
		}
		apply(event, len(line))
	}
	return nil, ctx.Err()
}

// dshEvent 只声明归约状态需要的元数据字段。
type dshEvent struct {
	Type            string          `json:"type"`
	Seq             *int64          `json:"seq"`
	Time            json.RawMessage `json:"time"`
	ID              string          `json:"id"`
	CWD             string          `json:"cwd"`
	DelegationDepth int             `json:"delegationDepth"`
	SourceEventSeqs []int64         `json:"sourceEventSeqs"`
	Data            struct {
		Title    string `json:"title"`
		Name     string `json:"name"`
		CallID   string `json:"callId"`
		ToolName string `json:"toolName"`
		ID       string `json:"id"`
		JobID    string `json:"jobId"`
	} `json:"data"`
}

func dshEventTime(raw json.RawMessage) time.Time {
	if len(raw) > 0 && raw[0] == '"' {
		var value string
		if json.Unmarshal(raw, &value) == nil {
			at, _ := time.Parse(time.RFC3339Nano, value)
			return at
		}
		return time.Time{}
	}
	value, err := strconv.ParseFloat(string(raw), 64)
	if err != nil || math.IsNaN(value) || value < -1<<63 || value >= 1<<63 {
		return time.Time{}
	}
	whole, fraction := math.Modf(value)
	if math.Abs(value) >= 1e11 {
		ms := int64(whole)
		return time.Unix(ms/1000, (ms%1000)*int64(time.Millisecond)+int64(math.Round(fraction*float64(time.Millisecond))))
	}
	return time.Unix(int64(whole), int64(math.Round(fraction*float64(time.Second))))
}

type dshInput struct {
	approval bool
	id       string
	seq      *int64
	detail   string
}

type dshSession struct {
	agent     model.Agent
	lastEvent time.Time
	seen      map[int64]struct{}
	ignored   bool
	turn      bool
	inputs    []dshInput
	jobs      map[string]struct{}
}

func (s *dshSession) apply(event dshEvent, fallbackID string, mtime time.Time) (bool, time.Time) {
	var id string
	if event.Type == "session" {
		id = firstText(model.CleanText(event.ID, model.MaxSessionID), s.agent.SessionID, model.CleanText(fallbackID, model.MaxSessionID))
		if s.agent.SessionID != "" && s.agent.SessionID != id {
			*s = dshSession{}
		}
		if event.DelegationDepth > 0 {
			s.agent.SessionID = id
			s.ignored = true
		}
	}
	if s.ignored || event.Type == "" {
		return false, time.Time{}
	}
	if event.Seq != nil {
		if _, seen := s.seen[*event.Seq]; seen {
			return false, time.Time{}
		}
		if s.seen == nil {
			s.seen = make(map[int64]struct{})
		}
		s.seen[*event.Seq] = struct{}{}
	}
	at := dshEventTime(event.Time)
	if at.After(s.lastEvent) {
		s.lastEvent = at
	}
	if at.IsZero() {
		at = mtime
	}
	data := event.Data
	switch event.Type {
	case "session":
		s.agent.Harness = DSH
		s.agent.SessionID = id
		project, _ := normalizeLocation(event.CWD)
		s.agent.Project = firstText(redact(project, model.MaxProject), s.agent.Project)
		if s.agent.State == "" {
			s.agent.State = model.StateIdle
			return true, at
		}
		return true, time.Time{}
	case "session/title":
		s.agent.Title = redact(data.Title, model.MaxTitle)
		return true, time.Time{}
	case "turn/start":
		s.turn = true
		s.inputs = nil
	case "step/start", "assistant/attempt", "user/message":
		s.turn = true
	case "tool/call":
		if dshQuestion(data.Name) {
			s.addInput(dshInput{id: data.CallID, seq: event.Seq, detail: "等待用户回答"})
		} else if len(s.inputs) == 0 {
			s.agent.State = model.StateRunning
			s.agent.Detail = ""
			if data.Name != "" {
				s.agent.Detail = redact("工具 "+data.Name, model.MaxDetail)
			}
			return true, at
		}
	case "tool/result":
		name := firstText(data.Name, data.ToolName)
		s.finishInput(false, data.CallID, event.SourceEventSeqs, name == "" || dshQuestion(name))
	case "approval/asked":
		detail := "等待工具授权"
		if data.ToolName != "" {
			detail = redact("等待授权: "+data.ToolName, model.MaxDetail)
		}
		s.addInput(dshInput{approval: true, id: data.ID, seq: event.Seq, detail: detail})
	case "approval/decided":
		s.finishInput(true, data.ID, event.SourceEventSeqs, true)
	case "job/registered":
		if data.JobID != "" {
			if s.jobs == nil {
				s.jobs = make(map[string]struct{})
			}
			s.jobs[data.JobID] = struct{}{}
		}
	case "job/settled":
		if _, active := s.jobs[data.JobID]; active {
			delete(s.jobs, data.JobID)
			if !s.turn && len(s.jobs) == 0 {
				s.inputs = nil
			}
		}
	case "turn/end":
		s.turn = false
		s.inputs = nil
	default:
		return true, time.Time{}
	}
	s.agent.Detail = ""
	switch {
	case len(s.inputs) != 0:
		s.agent.State = model.StateWaitingInput
		s.agent.Detail = s.inputs[len(s.inputs)-1].detail
	case s.turn:
		s.agent.State = model.StateRunning
	case len(s.jobs) != 0:
		s.agent.State = model.StateRunning
		s.agent.Detail = "后台任务运行中"
	default:
		s.agent.State = model.StateIdle
	}
	return true, at
}

func dshQuestion(name string) bool {
	return name == "ask_user_question" || name == "ask_user"
}

func (s *dshSession) addInput(input dshInput) {
	if input.id != "" {
		s.inputs = slices.DeleteFunc(s.inputs, func(item dshInput) bool {
			return item.approval == input.approval && item.id == input.id
		})
	}
	s.inputs = append(s.inputs, input)
}

func (s *dshSession) finishInput(approval bool, id string, sources []int64, fallback bool) {
	matched, single := -1, -1
	for i, input := range s.inputs {
		if input.approval != approval {
			continue
		}
		if id != "" && (input.id == id || input.id == "" && input.seq != nil && id == strconv.FormatInt(*input.seq, 10)) {
			s.inputs = slices.Delete(s.inputs, i, i+1)
			return
		}
		if input.seq != nil && slices.Contains(sources, *input.seq) {
			matched = i
		}
		if single == -1 {
			single = i
		} else {
			single = -2
		}
	}
	if matched == -1 && fallback && id == "" && len(sources) == 0 {
		matched = single
	}
	if matched >= 0 {
		s.inputs = slices.Delete(s.inputs, matched, matched+1)
	}
}
