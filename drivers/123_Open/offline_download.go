package pan123open

import (
	"context"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"litepan/internal/domain"
	"litepan/internal/driver"
	"litepan/internal/httpx"
)

const (
	pathOfflineDownload         = "/api/v1/offline/download"
	pathOfflineDownloadProcess  = "/api/v1/offline/download/process"
	offlineTaskMissingThreshold = 3

	// B 端（网页）未公开接口 host，用于磁力原生离线下载。
	// resolve/submit 不在官方 Open API 文档内，复用同一个 access_token。
	// 注：旧域名 www.123pan.com/b/api 已失效（2026-08 起返回 SPA 404），
	// 现迁移到 api.123278.com/b/api。
	bWebBase               = "https://api.123278.com/b/api"
	pathMagnetResolve      = "/v2/offline_download/task/resolve"
	pathMagnetSubmit       = "/v2/offline_download/task/submit"
	bWebUserAgent          = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/126.0.0.0 Safari/537.36"
)

type offlineDownloadCreateResp struct {
	TaskID jsonNumber `json:"taskID"`
}

type offlineDownloadProcessResp struct {
	Process float64 `json:"process"`
	Status  int     `json:"status"`
}

// --- 磁力原生离线下载（B 端未公开接口） ---

// magnetResolveResp 是 /task/resolve 的返回，解析磁力得到 resource 列表。
// 每条 resource 的 result==0 表示解析成功；err_code 非零时见 magnetResolveErrMsg。
type magnetResolveResp struct {
	List []magnetResource `json:"list"`
}

type magnetResource struct {
	// ResourceID 是 submit 时引用的资源 ID（123 返回字段名为 id）。
	ResourceID jsonNumber `json:"id"`
	Result     int        `json:"result"`
	ErrCode    int        `json:"err_code"`
	ErrMsg     string     `json:"err_msg"`
	Files      []magnetFile `json:"files"`
}

type magnetFile struct {
	// FileID 是 submit 时 select_file_id 的成员（123 返回字段名为 id）。
	FileID jsonNumber `json:"id"`
}

// magnetSubmitResp 是 /task/submit 的返回。
// task_id 在 data.task_list[0].task_id，可被官方 /api/v1/offline/download/process 查询。
type magnetSubmitResp struct {
	TaskList []magnetSubmitTask `json:"task_list"`
}

type magnetSubmitTask struct {
	TaskID  jsonNumber `json:"task_id"`
	Result  int        `json:"result"`
}

// jsonNumber 同时兼容 123 偶尔返回的数字或数字字符串。
type jsonNumber string

func (n *jsonNumber) UnmarshalJSON(data []byte) error {
	*n = jsonNumber(strings.Trim(string(data), `"`))
	return nil
}

func (d *Driver) OfflineDownloadCapabilities() driver.OfflineDownloadCapabilities {
	schemes := []string{"http", "https"}
	if d.add.EnableNativeMagnetBT {
		schemes = append(schemes, "magnet")
	}
	return driver.OfflineDownloadCapabilities{
		SupportsURLs:      true,
		SupportsBatchURLs: false,
		SupportsTorrent:   false,
		URLSchemes:        schemes,
		RootTargetAllowed: d.rootID() != "0",
		RemoteDelete:      false,
	}
}

func (d *Driver) AddOfflineURLs(ctx context.Context, req driver.OfflineURLRequest) ([]driver.OfflineAddResult, error) {
	if len(req.URLs) != 1 {
		return nil, domain.Errorf(domain.CodeValidation, "123 云盘一次只能提交一个离线下载链接")
	}
	rawURL := strings.TrimSpace(req.URLs[0])
	if rawURL == "" {
		return nil, domain.Errorf(domain.CodeValidation, "离线下载链接不能为空")
	}
	if isMagnetLink(rawURL) {
		return d.addMagnetOffline(ctx, rawURL, req)
	}
	body := map[string]any{"url": rawURL}
	if fileName := strings.TrimSpace(req.FileName); fileName != "" {
		body["fileName"] = fileName
	}
	parentID := d.normalizeParent(req.ParentID)
	if parentID != "0" {
		id, err := strconv.ParseInt(parentID, 10, 64)
		if err != nil || id <= 0 {
			return nil, domain.Errorf(domain.CodeValidation, "123 离线下载目标目录 ID 不正确")
		}
		body["dirID"] = id
	}
	var result offlineDownloadCreateResp
	if err := d.apiCall(ctx, http.MethodPost, pathOfflineDownload, nil, body, &result); err != nil {
		return nil, err
	}
	taskID := strings.TrimSpace(string(result.TaskID))
	if taskID == "" || taskID == "0" {
		return nil, domain.Errorf(domain.CodeDriverError, "123 离线下载响应缺少 taskID")
	}
	return []driver.OfflineAddResult{{
		Source:         rawURL,
		ProviderTaskID: taskID,
		Name:           strings.TrimSpace(req.FileName),
		Success:        true,
		Message:        "已提交到 123 云盘",
	}}, nil
}

func (d *Driver) RefreshOfflineTasks(ctx context.Context, refs []driver.OfflineTaskRef) ([]driver.OfflineTaskUpdate, error) {
	updates := make([]driver.OfflineTaskUpdate, 0, len(refs))
	for _, ref := range refs {
		taskID := strings.TrimSpace(ref.ProviderTaskID)
		if taskID == "" {
			continue
		}
		params := url.Values{"taskID": []string{taskID}}
		var result offlineDownloadProcessResp
		if err := d.apiCall(ctx, http.MethodGet, pathOfflineDownloadProcess, params, nil, &result); err != nil {
			if appErr, ok := domain.AsAppError(err); ok && appErr.Code == domain.CodeNotFound {
				if d.bumpOfflineMissing(taskID) < offlineTaskMissingThreshold {
					updates = append(updates, driver.OfflineTaskUpdate{
						ProviderTaskID: taskID,
						Status:         driver.OfflineStatusPending,
						Message:        "等待 123 云盘同步任务状态",
					})
					continue
				}
				d.clearOfflineMissing(taskID)
				updates = append(updates, driver.OfflineTaskUpdate{
					ProviderTaskID: taskID,
					Status:         driver.OfflineStatusFailed,
					Progress:       0,
					Message:        "任务已在 123 云盘侧移除",
					Error:          "123 离线任务已不存在",
				})
				continue
			}
			return nil, err
		}
		d.clearOfflineMissing(taskID)
		update := driver.OfflineTaskUpdate{
			ProviderTaskID: taskID,
			Progress:       int(result.Process + 0.5),
		}
		switch result.Status {
		case 0:
			update.Status = driver.OfflineStatusRunning
			update.Message = "正在由 123 云盘离线下载"
		case 1:
			update.Status = driver.OfflineStatusFailed
			update.Progress = 0
			update.Message = "离线下载失败"
			update.Error = "123 离线下载失败"
		case 2:
			update.Status = driver.OfflineStatusSuccess
			update.Progress = 100
			update.Message = "离线下载完成"
		case 3:
			update.Status = driver.OfflineStatusRetrying
			update.Message = "123 云盘正在重试离线下载"
		default:
			continue
		}
		updates = append(updates, update)
	}
	return updates, nil
}

func (d *Driver) bumpOfflineMissing(taskID string) int {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.offlineMissing == nil {
		d.offlineMissing = make(map[string]int)
	}
	d.offlineMissing[taskID]++
	return d.offlineMissing[taskID]
}

func (d *Driver) clearOfflineMissing(taskID string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.offlineMissing == nil {
		return
	}
	delete(d.offlineMissing, taskID)
}

// --- 磁力原生离线下载（B 端未公开接口） ---
//
// 仅移植 add_mag.py 中 resolve → submit 两个离线 API 调用：
//   1. resolve 解析磁力，拿到 resource_id 与其下全部文件 id
//   2. submit 选中全部文件一次提交到指定目录
// 不继承上游"只挑视频文件"的硬编码；磁力识别与批量循环交给公共层。

func isMagnetLink(raw string) bool {
	return strings.HasPrefix(strings.ToLower(strings.TrimSpace(raw)), "magnet:")
}

// bWebCall 调用 123 B 端未公开接口，复用同一 access_token 与自动刷新，
// 但使用网页端 host 与 UA（不带 Platform: open_platform 头）。
func (d *Driver) bWebCall(ctx context.Context, method, path string, body, out any) error {
	if err := d.waitOperationDelay(ctx); err != nil {
		return err
	}
	err := d.bWebRequest(ctx, method, path, d.currentToken(), body, out)
	if ae, ok := domain.AsAppError(err); ok && ae.Code == domain.CodeAuthExpired {
		newTok, rerr := d.doRefresh(ctx)
		if rerr != nil {
			return rerr
		}
		if err := d.waitOperationDelay(ctx); err != nil {
			return err
		}
		return d.bWebRequest(ctx, method, path, newTok, body, out)
	}
	return err
}

// parseOfflineResponse 是 Open API 与 B 端共用的响应收尾：
// 状态码判定 + data 信封解析 + 业务错误码映射。
// label 用于在非 200 的错误信息里区分来源（如"磁力离线"）。
func parseOfflineResponse(resp *http.Response, data []byte, out any, label string) error {
	if resp.StatusCode == http.StatusUnauthorized {
		return domain.Errf(domain.CodeAuthExpired)
	}
	if resp.StatusCode != http.StatusOK {
		return domain.Errorf(domain.CodeDriverError, "123 %s HTTP %d: %s", label, resp.StatusCode, httpx.Truncate(data, 300))
	}
	env, err := httpx.ParseDataEnvelope(data, out)
	if err != nil {
		return domain.Wrap(domain.CodeDriverError, err)
	}
	if env.Code != 0 {
		return mapAPIError(env.Code, env.Message)
	}
	return nil
}

func (d *Driver) bWebRequest(ctx context.Context, method, path, token string, body, out any) error {
	req, err := httpx.NewJSONRequest(ctx, method, bWebBase+path, nil, body)
	if err != nil {
		return domain.Wrap(domain.CodeInternal, err)
	}
	httpx.SetHeaders(req, map[string]string{
		"User-Agent":    bWebUserAgent,
		"Authorization": "Bearer " + token,
		"platform":      "web",
		"app-version":   "3",
	})
	resp, data, err := httpx.Execute(d.client, req, httpx.DefaultReadLimit)
	if err != nil {
		return domain.Wrap(domain.CodeDriverError, err)
	}
	return parseOfflineResponse(resp, data, out, "磁力离线")
}

// addMagnetOffline 走 resolve → submit 提交一条磁力离线任务。
func (d *Driver) addMagnetOffline(ctx context.Context, magnetURL string, req driver.OfflineURLRequest) ([]driver.OfflineAddResult, error) {
	// 1. 解析磁力，取第一个 resource 及其下全部文件。
	var resolved magnetResolveResp
	if err := d.bWebCall(ctx, http.MethodPost, pathMagnetResolve, map[string]any{"urls": magnetURL}, &resolved); err != nil {
		return nil, err
	}
	if len(resolved.List) == 0 {
		return nil, domain.Errorf(domain.CodeDriverError, "123 磁力离线解析未返回资源")
	}
	resource := resolved.List[0]
	if resource.Result != 0 {
		return nil, domain.Errorf(domain.CodeDriverError, "123 磁力离线解析失败：%s", magnetResolveErrMsg(resource.ErrCode, resource.ErrMsg))
	}
	resourceID := strings.TrimSpace(string(resource.ResourceID))
	if resourceID == "" {
		return nil, domain.Errorf(domain.CodeDriverError, "123 磁力离线解析缺少 resource_id")
	}
	fileIDs := make([]string, 0, len(resource.Files))
	for _, f := range resource.Files {
		if id := strings.TrimSpace(string(f.FileID)); id != "" {
			fileIDs = append(fileIDs, id)
		}
	}
	if len(fileIDs) == 0 {
		return nil, domain.Errorf(domain.CodeDriverError, "123 磁力离线解析未返回文件")
	}

	// 2. 提交全部文件到目标目录。
	uploadDir, err := d.magnetUploadDir(req.ParentID)
	if err != nil {
		return nil, err
	}
	selectIDs := make([]jsonNumber, 0, len(fileIDs))
	for _, id := range fileIDs {
		selectIDs = append(selectIDs, jsonNumber(id))
	}
	submitBody := map[string]any{
		"resource_list": []map[string]any{{
			"resource_id":    resourceID,
			"select_file_id": selectIDs,
		}},
		"upload_dir": uploadDir,
	}
	var submitted magnetSubmitResp
	if err := d.bWebCall(ctx, http.MethodPost, pathMagnetSubmit, submitBody, &submitted); err != nil {
		return nil, err
	}

	result := driver.OfflineAddResult{
		Source:  magnetURL,
		Name:    strings.TrimSpace(req.FileName),
		Success: true,
		Message: "已提交到 123 云盘磁力离线",
	}
	if len(submitted.TaskList) == 0 {
		// 提交成功但无 task_id：标记已提交，进度不可追踪。
		result.Message = "已提交到 123 云盘磁力离线（进度不可追踪）"
		return []driver.OfflineAddResult{result}, nil
	}
	task := submitted.TaskList[0]
	if task.Result != 0 {
		return nil, domain.Errorf(domain.CodeDriverError, "123 磁力离线提交失败：result=%d", task.Result)
	}
	// task_id 可被官方 /api/v1/offline/download/process 查询，复用现有刷新逻辑。
	result.ProviderTaskID = strings.TrimSpace(string(task.TaskID))
	return []driver.OfflineAddResult{result}, nil
}

// magnetResolveErrMsg 把 resolve 的 err_code 映射成可读文案。
func magnetResolveErrMsg(code int, raw string) string {
	switch code {
	case 0:
		return ""
	case 1:
		return "链接无法访问或不支持"
	case 2:
		return "链接已失效"
	case 3:
		return "服务繁忙（限流），请稍后重试"
	case 4:
		return "链接格式错误"
	case 5:
		return "链接已存在离线任务"
	default:
		if raw != "" {
			return raw
		}
		return "未知错误[" + strconv.Itoa(code) + "]"
	}
}

// magnetUploadDir 把 ParentID 归一化为 submit 需要的目录 ID（int）。
func (d *Driver) magnetUploadDir(parentID string) (int64, error) {
	pid := d.normalizeParent(parentID)
	if pid == "0" {
		return 0, nil
	}
	id, err := strconv.ParseInt(pid, 10, 64)
	if err != nil || id < 0 {
		return 0, domain.Errorf(domain.CodeValidation, "123 磁力离线下载目标目录 ID 不正确")
	}
	return id, nil
}
