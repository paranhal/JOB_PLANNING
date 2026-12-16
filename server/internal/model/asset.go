package model

import (
	"fmt"
	"path/filepath"
	"strings"
	"time"
)

// Asset 설치 기본정보 (기획서 §6.1)
type Asset struct {
	AssetID           string `json:"asset_id"`
	CustomerID        string `json:"customer_id"`
	ProductName       string `json:"product_name"`
	ProductType       string `json:"product_type"`     // 제품구분 코드: SW, HW, 서버 등
	ProductCategory   string `json:"product_category"` // 제품분류: 홈페이지, 전자도서관, 모바일, RFID자동화, 자료관리, 기타
	ProductGroupID    string `json:"product_group_id"` // 95-64 제품군 PG-####
	ModelName         string `json:"model_name"`
	Manufacturer      string `json:"manufacturer"`
	SerialNumber      string `json:"serial_number"`
	InstallDate       string `json:"install_date"`
	RetireDate        string `json:"retire_date"`
	InstallerType     string `json:"installer_type"` // 자사, 타사, 제조사, 협력사, 미상
	OriginalInstaller string `json:"original_installer"`
	OperationStatus   string `json:"operation_status"` // 운영중, 점검중, 장애, 철수, 폐기
	ManagementType    string `json:"management_type"`  // 직접유지보수, 장애대응, 타사장비 등
	IsManaged         bool   `json:"is_managed"`
	// 유지보수 계약 (기획서 §6.1) — 관리유형과 별개
	MaintContractType string    `json:"maint_contract_type"` // paid/free/call/none
	MaintCycle        string    `json:"maint_cycle"`         // monthly/quarterly/semi/odd_bimonthly/even_bimonthly 또는 직접입력 문구
	MaintStartDate    string    `json:"maint_start_date"`
	MaintEndDate      string    `json:"maint_end_date"`
	MaintBillingParty string    `json:"maint_billing_party"`
	MaintBillingCycle string    `json:"maint_billing_cycle"`
	RequesterType     string    `json:"requester_type"` // 고객직접, 제조사, 협력사 등
	RequesterName     string    `json:"requester_name"`
	CustomerContactID string    `json:"customer_contact_id"`
	OurContact        string    `json:"our_contact"`
	BuildingID        string    `json:"building_id"`
	FloorID           string    `json:"floor_id"`
	RoomID            string    `json:"room_id"`
	LocBuildingName   string    `json:"loc_building_name"` // 건물명 (전용 필드)
	LocFloorName      string    `json:"loc_floor_name"`    // 층 (전용 필드)
	LocRoomName       string    `json:"loc_room_name"`     // 호·실명 (전용 필드)
	InstallLocation   string    `json:"install_location"`  // 설치위치 — 동일층·동일실·동일모델 구분 (AS 접수 중요)
	LocationDetail    string    `json:"location_detail"`   // 상세위치(보조 서술)
	Notes             string    `json:"notes"`
	ProjectID         string    `json:"project_id"` // 사업(프로젝트) work_projects
	SalesOrderID      string    `json:"sales_order_id"`
	CreatedAt         time.Time `json:"created_at"`
	UpdatedAt         time.Time `json:"updated_at"`

	// JOIN용
	OrgName      string `json:"org_name,omitempty"`
	BuildingName string `json:"building_name,omitempty"`
	FloorName    string `json:"floor_name,omitempty"`
	RoomName     string `json:"room_name,omitempty"`
	ProjectName  string `json:"project_name,omitempty"`
	AsCount      int    `json:"as_count,omitempty"`
	InstallYears int    `json:"install_years,omitempty"` // 설치연수 (영업활용)
}

// 운영상태 코드 (codes.operation_status) §35.2
const (
	AssetOpOperating   = "operating"
	AssetOpMaintenance = "maintenance"
	AssetOpFault       = "fault"
	AssetOpRetired     = "retired"
	AssetOpDisposed    = "disposed"
)

// 관리유형 코드값 (codes.management_type)
const ManagementTypeThirdParty = "third_party"
const InstallerTypeSelf = "self"

func (a *Asset) MaintFieldsEmpty() bool {
	if a == nil {
		return true
	}
	return strings.TrimSpace(a.MaintContractType) == "" &&
		strings.TrimSpace(a.MaintCycle) == "" &&
		strings.TrimSpace(a.MaintStartDate) == "" &&
		strings.TrimSpace(a.MaintEndDate) == "" &&
		strings.TrimSpace(a.MaintBillingParty) == "" &&
		strings.TrimSpace(a.MaintBillingCycle) == ""
}

// IsThirdPartyEquipment 당사가 장비를 유지보수하지 않는 타사 장비(연동·환경 참고용).
func (a *Asset) IsThirdPartyEquipment() bool {
	if a == nil {
		return false
	}
	return strings.EqualFold(strings.TrimSpace(a.ManagementType), ManagementTypeThirdParty)
}

// AssetSWDetail SW 설치 상세정보 (기획서 §6.2)
type AssetSWDetail struct {
	SWDetailID   string    `json:"sw_detail_id"`
	AssetID      string    `json:"asset_id"`
	SoftwareName string    `json:"software_name"`
	Version      string    `json:"version"`
	InstallType  string    `json:"install_type"` // PC설치형, 서버형, 웹형
	HWInfo       string    `json:"hw_info"`
	OS           string    `json:"os"`
	OSVersion    string    `json:"os_version"`
	DBMS         string    `json:"dbms"`
	DBVersion    string    `json:"db_version"`
	AccessMethod string    `json:"access_method"` // RDP, 웹 등
	AccessURL    string    `json:"access_url"`
	InstallPath  string    `json:"install_path"`
	BackupPath   string    `json:"backup_path"`
	ConfigPath   string    `json:"config_path"`
	CreatedAt    time.Time `json:"created_at"`
}

// PerformanceRelation 수행관계 (기획서 §7)
type PerformanceRelation struct {
	RelationID   string    `json:"relation_id"`
	CustomerID   string    `json:"customer_id"`
	AssetID      string    `json:"asset_id"`
	RelationType string    `json:"relation_type"` // 제조사 요청 수행, 협력사 요청 수행 등
	CompanyType  string    `json:"company_type"`  // 제조사, 협력사, 원청사, 고객기관
	CompanyName  string    `json:"company_name"`
	ContactName  string    `json:"contact_name"`
	ContactPhone string    `json:"contact_phone"`
	ContactEmail string    `json:"contact_email"`
	StartDate    string    `json:"start_date"`
	EndDate      string    `json:"end_date"`
	IsActive     bool      `json:"is_active"`
	Notes        string    `json:"notes"`
	CreatedAt    time.Time `json:"created_at"`
}

// Attachment 첨부파일 (기획서 §12)
type Attachment struct {
	AttachmentID string    `json:"attachment_id"`
	RefType      string    `json:"ref_type"` // AttachRef* 상수. 폼 분기만 AttachFormReceipt
	RefID        string    `json:"ref_id"`
	FileName     string    `json:"file_name"`
	FilePath     string    `json:"file_path"`
	FileSize     int64     `json:"file_size"`
	MIMEType     string    `json:"mime_type"`
	Keywords     string    `json:"keywords"` // 설치사진 등 검색·매뉴얼용 키워드
	SlotNo       int       `json:"slot_no"`  // 자산 이미지 슬롯 1~3
	ActionSetID  string    `json:"action_set_id,omitempty"`
	UploadedAt   time.Time `json:"uploaded_at"`
}

// DisplayName 화면에 보여줄 원본 파일명. 경로·타임스탬프 접두사는 숨긴다.
func (a Attachment) DisplayName() string {
	name := strings.TrimSpace(a.FileName)
	if name == "" {
		name = filepath.Base(strings.ReplaceAll(a.FilePath, "\\", "/"))
	}
	name = filepath.Base(name)
	if i := strings.Index(name, "_"); i > 0 {
		prefix := name[:i]
		allDigits := true
		for _, r := range prefix {
			if r < '0' || r > '9' {
				allDigits = false
				break
			}
		}
		if allDigits && len(prefix) >= 13 && i+1 < len(name) {
			return name[i+1:]
		}
	}
	return name
}

// 첨부 ref_type 은 여기만 쓴다. 자리마다 문자열을 적으면 사진이 조용히 사라진다. 40-F
const (
	AttachRefAsset         = "asset"
	AttachRefAS            = "as"
	AttachRefASActionPhoto = "as_action_photo"
	AttachRefASReport      = "as_report"
	AttachRefWorkActivity  = "work_activity"
	AttachRefSalesOrder    = "sales_order"
	AttachRefSalesDelivery = "sales_delivery"
	AttachRefASKB          = "as_kb"
	AttachRefSalesProject  = "sales_project"
	AttachFormReceipt      = "as_receipt" // 폼 분기용. DB 값은 AttachRefAS
)

const (
	RefTypeAsset         = AttachRefAsset
	RefTypeAS            = AttachRefAS
	RefTypeASReceipt     = AttachFormReceipt
	RefTypeASActionPhoto = AttachRefASActionPhoto
	RefTypeASReport      = AttachRefASReport
	RefTypeWorkActivity  = AttachRefWorkActivity
	RefTypeSalesOrder    = AttachRefSalesOrder
	RefTypeSalesDelivery = AttachRefSalesDelivery
	RefTypeASKB          = AttachRefASKB
	RefTypeWorkTask      = "work_task"
	RefTypeSalesProject  = AttachRefSalesProject
)

// CanonicalAttachRef 옛 as_receipt 를 as 로 본다. 40-F
func CanonicalAttachRef(refType string) string {
	s := strings.TrimSpace(refType)
	if s == AttachFormReceipt {
		return AttachRefAS
	}
	return s
}

const (
	MaxReceiptPhotos = 10
	MaxActionPhotos  = 3
	MaxReceiptBytes  = 20 << 20 // 20MB
	MaxKBPhotoBytes  = 10 << 20 // 10MB 사진·문서
	MaxKBVideoBytes  = 50 << 20 // 50MB 동영상
	MaxKBVideos      = 2
	UploadWarnBytes  = 1 << 30 // 1GB 경고
	UploadAlertBytes = 5 << 30 // 5GB 위험 (50MB×100)
)

// IsImage 접수 사진 썸네일 대상. HEIC는 업로드 시 JPEG로 바뀌지만 원본명으로도 판별한다.
func (a Attachment) IsImage() bool {
	mime := strings.ToLower(strings.TrimSpace(a.MIMEType))
	if strings.HasPrefix(mime, "image/") {
		return true
	}
	name := strings.ToLower(a.FileName)
	if name == "" {
		name = strings.ToLower(a.FilePath)
	}
	ext := filepath.Ext(name)
	switch ext {
	case ".jpg", ".jpeg", ".png", ".webp", ".gif", ".heic", ".heif", ".bmp":
		return true
	}
	return false
}

// LooksLikeVideo 지식 첨부의 동영상. mp4·mov·webm 만. §41.12
func LooksLikeVideo(name, mime string) bool {
	_ = mime
	switch strings.ToLower(filepath.Ext(name)) {
	case ".mp4", ".mov", ".webm":
		return true
	}
	return false
}

func VideoMIME(name string) string {
	switch strings.ToLower(filepath.Ext(name)) {
	case ".mp4":
		return "video/mp4"
	case ".mov":
		return "video/quicktime"
	case ".webm":
		return "video/webm"
	default:
		return "application/octet-stream"
	}
}

func (a Attachment) IsVideo() bool {
	return LooksLikeVideo(a.FileName, a.MIMEType) || LooksLikeVideo(a.FilePath, a.MIMEType)
}

func FormatByteSize(n int64) string {
	if n < 0 {
		n = 0
	}
	const kb, mb, gb = 1024, 1024 * 1024, 1024 * 1024 * 1024
	switch {
	case n >= gb:
		return fmt.Sprintf("%.1fGB", float64(n)/float64(gb))
	case n >= mb:
		return fmt.Sprintf("%dMB", (n+mb/2)/mb)
	case n >= kb:
		return fmt.Sprintf("%dKB", (n+kb/2)/kb)
	default:
		return fmt.Sprintf("%dB", n)
	}
}

func SizeLimitMessage(limit, got int64) string {
	return fmt.Sprintf("%s 까지 올릴 수 있습니다 (지금 %s)", FormatByteSize(limit), FormatByteSize(got))
}

func KBAttachReject(name, mime string, size int64, videoAlready int) string {
	if LooksLikeVideo(name, mime) {
		if size > MaxKBVideoBytes {
			return SizeLimitMessage(MaxKBVideoBytes, size)
		}
		if videoAlready >= MaxKBVideos {
			return "동영상은 한 건에 2개까지입니다"
		}
		return ""
	}
	if size > MaxKBPhotoBytes {
		return SizeLimitMessage(MaxKBPhotoBytes, size)
	}
	return ""
}

func publicUploadURL(filePath string) string {
	p := strings.ReplaceAll(filePath, "\\", "/")
	const prefix = "data/uploads/"
	if i := strings.Index(p, prefix); i >= 0 {
		return "/uploads/" + p[i+len(prefix):]
	}
	if strings.HasPrefix(p, "uploads/") {
		return "/" + p
	}
	return ""
}

// PublicURL 원본(축소본) 공개 경로.
func (a Attachment) PublicURL() string {
	return publicUploadURL(a.FilePath)
}

// ThumbURL 썸네일 공개 경로. 없으면 원본 URL.
func (a Attachment) ThumbURL() string {
	if !a.IsImage() {
		return ""
	}
	p := strings.ReplaceAll(a.FilePath, "\\", "/")
	ext := filepath.Ext(p)
	thumb := strings.TrimSuffix(p, ext) + "_thumb.jpg"
	if u := publicUploadURL(thumb); u != "" {
		return u
	}
	return a.PublicURL()
}

// AssetImageSlot 자산 상세/수정 화면용 사진 슬롯(최대 3)
type AssetImageSlot struct {
	Slot     int    `json:"slot"`
	ID       string `json:"id,omitempty"`
	Name     string `json:"name,omitempty"`
	URL      string `json:"url,omitempty"`
	Keywords string `json:"keywords,omitempty"`
}

// AccessInfoReference 접속정보참조 (기획서 §6.3)
type AccessInfoReference struct {
	AccessInfoID  string    `json:"access_info_id"`
	AssetID       string    `json:"asset_id"`
	FilePath      string    `json:"file_path"`
	StorageMethod string    `json:"storage_method"` // 암호화파일, 금고시스템, 별도저장소
	LastVerified  string    `json:"last_verified"`
	ManagedBy     string    `json:"managed_by"`
	Notes         string    `json:"notes"`
	CreatedAt     time.Time `json:"created_at"`
}

// Code 코드관리 (기획서 §11)
type Code struct {
	CodeID    string `json:"code_id"`
	CodeGroup string `json:"code_group"`
	CodeValue string `json:"code_value"`
	CodeName  string `json:"code_name"`
	SortOrder int    `json:"sort_order"`
	IsActive  bool   `json:"is_active"`
}

// AssetSupportEvent 자산 상세 「지원 이력」 한 줄. AS와 행정/지원을 시간순으로. §48.4
type AssetSupportEvent struct {
	Kind        string `json:"kind"` // as | admin
	ID          string `json:"id"`
	Number      string `json:"number"`
	Date        string `json:"date"`
	Title       string `json:"title"`
	Href        string `json:"href"`
	Status      string `json:"status"`
	StatusLabel string `json:"status_label"`
	SortAt      string `json:"-"`
	Affected    bool   `json:"affected,omitempty"` // 95-201 영향 장비로 연결된 AS
}

// User 사용자 (기획서 §10)
type User struct {
	UserID             string    `json:"user_id"`
	Username           string    `json:"username"`
	PasswordHash       string    `json:"password_hash"`
	FullName           string    `json:"full_name"`
	Role               string    `json:"role"` // admin, tech, sales, office, observer
	BaseRole           string    `json:"base_role,omitempty"`
	Permissions        string    `json:"permissions"` // CSV 권한 키
	IsActive           bool      `json:"is_active"`
	OrgID              string    `json:"org_id,omitempty"`
	Mobile             string    `json:"mobile,omitempty"`
	Tel                string    `json:"tel,omitempty"`
	Email              string    `json:"email,omitempty"`
	SignaturePath      string    `json:"signature_path,omitempty"`
	SignaturePath2     string    `json:"signature_path2,omitempty"`
	LinkedUserID       string    `json:"linked_user_id,omitempty"` // 95-273: 조직관리자 계정에 연결한 실제 사용자 ID
	SignatureBox       string    `json:"signature_box,omitempty"`
	ProfileDone        bool      `json:"profile_done,omitempty"`
	UsernameChangedAt  string    `json:"username_changed_at,omitempty"`
	IsTest             bool      `json:"is_test,omitempty"`
	IsReadOnly         bool      `json:"is_readonly,omitempty"`
	DeletedAt          string    `json:"deleted_at,omitempty"`
	DeletedBy          string    `json:"deleted_by,omitempty"`
	DeleteReason       string    `json:"delete_reason,omitempty"`
	MustChangePassword bool      `json:"must_change_password,omitempty"`
	CreatedAt          time.Time `json:"created_at"`
}

// PermList EffectivePermissions 편의
func (u *User) PermList() []string {
	if u == nil {
		return nil
	}
	return EffectivePermissions(u.Role, u.Permissions)
}

// HasPerm 권한 체크
func (u *User) HasPerm(key string) bool {
	if u == nil {
		return false
	}
	if IsAdminGrade(u.Role) {
		return true
	}
	return HasPermission(u.PermList(), key)
}
