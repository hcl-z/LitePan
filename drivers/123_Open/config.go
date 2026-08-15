package pan123open

import "litepan/pkg/jsonvalue"

type flexString = jsonvalue.FlexibleString

type Addition struct {
	AccessToken  string     `json:"access_token" label:"访问令牌 access_token" type:"password" form:"required,pair=auth"`
	RefreshToken string     `json:"refresh_token" label:"刷新令牌 refresh_token" type:"password" form:"required,pair=auth"`
	DownloadMode string     `json:"download_mode" label:"下载模式" type:"select" options:"redirect:302重定向,proxy:本机代理" default:"redirect" form:"pair=opts2"`
	DeleteMode   string     `json:"delete_mode" label:"删除模式" type:"select" options:"trash:移动到回收站" default:"trash" form:"pair=opts2"`
	RootFolderID string     `json:"root_folder_id" label:"根目录ID（默认 0）" default:"0" form:"pair=opts1"`
	CacheTTL     flexString `json:"cache_ttl" label:"缓存时间(分钟)" type:"number" default:"30" form:"pair=opts1"`
	// EnableNativeMagnetBT 开启后，磁力链接走 123 服务端原生离线 BT（未公开 B 端接口），
	// 而非本地 BT 下载再上传。默认关闭：该接口不在官方 Open API 文档内，失败时请改用内置下载器。
	EnableNativeMagnetBT bool `json:"enable_native_magnet_bt" label:"磁力原生离线" type:"select" options:"false:关闭,true:开启" default:"false" form:"pair=opts2"`
}
