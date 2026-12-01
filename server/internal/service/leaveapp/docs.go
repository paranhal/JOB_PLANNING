package leaveapp

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/google/uuid"
)

// 95-235: 승인·취소 시점의 근태허가원 HWPX 를 파일로 고정 보관한다.
// 파일 경로·이름은 서버가 정하고 사용자 입력은 쓰지 않는다. 생성은 결재 트랜잭션 밖(백그라운드)에서 하며
// 실패해도 결재에는 영향이 없다.

const (
	DocApproved  = "approved"
	DocCancelled = "cancelled"

	DocMaxAttempts = 3
)

// Document leave_documents 한 행.
type Document struct {
	DocID, LeaveReqID, Kind string
	FilePath, SHA256        string
	Size                    int64
	Status, Error           string
	Attempts                int
	QueuedAt, GeneratedAt   string
}

func (s *Service) docDir() string {
	if s != nil && strings.TrimSpace(s.DocDir) != "" {
		return s.DocDir
	}
	return filepath.Join("data", "leave_docs")
}

// QueueDocTx 승인·취소 트랜잭션 안에서 보관 대기 행을 만든다. 실패는 무시한다(결재를 막지 않는다).
// 이미 있으면 건드리지 않는다(승인본은 한 번 고정되면 바뀌지 않는다).
func (s *Service) QueueDocTx(tx *sql.Tx, leaveID, kind string) {
	if tx == nil || leaveID == "" || (kind != DocApproved && kind != DocCancelled) {
		return
	}
	_, _ = tx.Exec(`INSERT OR IGNORE INTO leave_documents(doc_id, leave_req_id, kind, status) VALUES(?,?,?, 'pending')`,
		"LD-"+uuid.NewString(), leaveID, kind)
}

// QueueDoc 트랜잭션 밖(백필 등)에서 대기 행을 만든다. 새로 만들었으면 true.
func (s *Service) QueueDoc(leaveID, kind string) (bool, error) {
	res, err := s.DB.Exec(`INSERT OR IGNORE INTO leave_documents(doc_id, leave_req_id, kind, status) VALUES(?,?,?, 'pending')`,
		"LD-"+uuid.NewString(), leaveID, kind)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n > 0, nil
}

const docCols = `doc_id, leave_req_id, kind, file_path, sha256, size, status, error, attempts, queued_at, generated_at`

func scanDoc(sc interface{ Scan(...interface{}) error }) (*Document, error) {
	var d Document
	if err := sc.Scan(&d.DocID, &d.LeaveReqID, &d.Kind, &d.FilePath, &d.SHA256, &d.Size, &d.Status, &d.Error,
		&d.Attempts, &d.QueuedAt, &d.GeneratedAt); err != nil {
		return nil, err
	}
	return &d, nil
}

// Doc 문서 보관 행. 없으면 nil.
func (s *Service) Doc(leaveID, kind string) (*Document, error) {
	d, err := scanDoc(s.DB.QueryRow(`SELECT `+docCols+` FROM leave_documents WHERE leave_req_id=? AND kind=?`, leaveID, kind))
	if err == sql.ErrNoRows {
		return nil, nil
	}
	return d, err
}

// safeName 파일명에 쓸 수 있는 문자만 남긴다.
func safeName(id string) string {
	var b strings.Builder
	for _, r := range id {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '-', r == '_':
			b.WriteRune(r)
		}
	}
	if b.Len() == 0 || b.Len() != len(id) {
		h := sha256.Sum256([]byte(id))
		return hex.EncodeToString(h[:8])
	}
	return b.String()
}

// GenerateDoc 한 건을 만든다. 성공하면 ok, 실패하면 시도 횟수를 올리고 3회째에 failed 로 둔다.
func (s *Service) GenerateDoc(d *Document) error {
	if d == nil {
		return nil
	}
	err := s.generateDoc(d)
	if err == nil {
		return nil
	}
	attempts := d.Attempts + 1
	status := "pending"
	if attempts >= DocMaxAttempts {
		status = "failed"
	}
	msg := err.Error()
	if len(msg) > 300 {
		msg = msg[:300]
	}
	_, _ = s.DB.Exec(`UPDATE leave_documents SET attempts=?, status=?, error=? WHERE doc_id=?`, attempts, status, msg, d.DocID)
	return err
}

func (s *Service) generateDoc(d *Document) error {
	req, err := s.Get(d.LeaveReqID)
	if err != nil || req == nil {
		return fmt.Errorf("신청서가 없다")
	}
	switch d.Kind {
	case DocApproved:
		if req.Status != "approved" && req.Status != "cancelled" {
			return fmt.Errorf("승인된 문서가 아니다")
		}
	case DocCancelled:
		if req.Status != "cancelled" {
			return fmt.Errorf("취소된 문서가 아니다")
		}
	default:
		return fmt.Errorf("알 수 없는 종류")
	}
	out, _, err := s.FillHWPX(d.LeaveReqID)
	if err != nil {
		return err
	}
	if len(out) == 0 {
		return fmt.Errorf("빈 문서")
	}
	dir := filepath.Join(s.docDir(), s.now().Format("2006"))
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return err
	}
	rel := filepath.Join(s.now().Format("2006"), safeName(d.LeaveReqID)+"_"+d.Kind+".hwpx")
	full := filepath.Join(s.docDir(), rel)
	tmp := full + ".tmp"
	if err := os.WriteFile(tmp, out, 0o640); err != nil {
		return err
	}
	if err := os.Rename(tmp, full); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	sum := sha256.Sum256(out)
	_, err = s.DB.Exec(`UPDATE leave_documents SET file_path=?, sha256=?, size=?, status='ok', error='', attempts=attempts+1,
		generated_at=? WHERE doc_id=?`, rel, hex.EncodeToString(sum[:]), len(out), s.now().Format("2006-01-02 15:04:05"), d.DocID)
	return err
}

// RunPendingDocs 대기 중인 문서를 만든다(시도 3회 미만). 처리한 건수와 실패 건수를 돌려준다.
func (s *Service) RunPendingDocs(limit int) (done, failed int) {
	if s == nil || s.DB == nil {
		return 0, 0
	}
	if limit <= 0 {
		limit = 20
	}
	rows, err := s.DB.Query(`SELECT `+docCols+` FROM leave_documents WHERE status='pending' AND attempts<? ORDER BY queued_at LIMIT ?`,
		DocMaxAttempts, limit)
	if err != nil {
		return 0, 0
	}
	var list []*Document
	for rows.Next() {
		if d, err := scanDoc(rows); err == nil {
			list = append(list, d)
		}
	}
	rows.Close()
	for _, d := range list {
		if err := s.GenerateDoc(d); err != nil {
			failed++
			log.Printf("leave doc %s/%s: %v", d.LeaveReqID, d.Kind, err)
		} else {
			done++
		}
	}
	return done, failed
}

// StartDocWorker 기동 직후 1회 + 주기적으로 대기 문서를 만든다. ctx 가 끝나면 멈춘다.
func (s *Service) StartDocWorker(ctx context.Context, every time.Duration) {
	if s == nil || s.DB == nil {
		return
	}
	if every <= 0 {
		every = 15 * time.Second
	}
	go func() {
		s.RunPendingDocs(20)
		t := time.NewTicker(every)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				s.RunPendingDocs(20)
			}
		}
	}()
}

// RegenerateDoc 실패한 문서를 다시 만들도록 대기로 되돌린다. 이미 성공한 문서는 고정본이므로 바꾸지 않는다.
func (s *Service) RegenerateDoc(leaveID, kind string) error {
	res, err := s.DB.Exec(`UPDATE leave_documents SET status='pending', attempts=0, error='' WHERE leave_req_id=? AND kind=? AND status='failed'`, leaveID, kind)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return fmt.Errorf("다시 만들 수 있는 실패 건이 아니다")
	}
	return nil
}

// ReadDoc 보관한 파일을 읽는다. 경로가 보관 폴더 밖이거나 해시가 다르면 오류.
func (s *Service) ReadDoc(d *Document) ([]byte, string, error) {
	if d == nil || d.Status != "ok" || d.FilePath == "" {
		return nil, "", fmt.Errorf("보관된 문서가 없다")
	}
	base, err := filepath.Abs(s.docDir())
	if err != nil {
		return nil, "", err
	}
	full, err := filepath.Abs(filepath.Join(base, d.FilePath))
	if err != nil || !strings.HasPrefix(full, base+string(filepath.Separator)) {
		return nil, "", fmt.Errorf("잘못된 경로")
	}
	b, err := os.ReadFile(full)
	if err != nil {
		return nil, "", err
	}
	sum := sha256.Sum256(b)
	if hex.EncodeToString(sum[:]) != d.SHA256 {
		return nil, "", fmt.Errorf("보관 문서가 손상되었다")
	}
	req, _ := s.Get(d.LeaveReqID)
	name := d.LeaveReqID
	if req != nil && req.DocNo != "" {
		name = strings.ReplaceAll(req.DocNo, "/", "-")
	}
	if d.Kind == DocCancelled {
		name += "_취소"
	}
	return b, name + ".hwpx", nil
}
