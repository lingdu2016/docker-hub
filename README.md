# docker-hub

多项目合集仓库，各子项目独立维护构建配置与 GitHub Actions 工作流，推送镜像至 GitHub Container Registry (GHCR)。

## Packages 镜像对应说明

<!-- PACKAGES:START -->
| 项&#8288;目&nbsp;project | 镜&#8288;像&#8288;地&#8288;址&nbsp;image | 更&#8288;新&#8288;日&#8288;期 |
| :--- | :--- | :--- |
| **render‑songloft** | <code>ghcr.io/lingdu2016/render-songloft:latest@<wbr>sha256:fa04c1e2e62ee863f3aaf831ae770e8ce1c459fad5772dec9b7cb1b2fc1d6076</code> | 2026‑12‑27 |
| **workjilu** | <code>ghcr.io/lingdu2016/workjilu:latest@<wbr>sha256:488c01d49b3d4b6fb84d6bf876893d54a5f6752b6f834e124fa55ef997971be9</code> | 2026‑12‑27 |
<!-- PACKAGES:END -->

- 上表由 `sync-readme.yml` 根据各子项目的构建上报自动维护，反映最近一次成功构建，不等同于 GHCR 后台的全量包列表。
- GHCR 包名按小写平级维护，不在仓库名下再套子路径。

## 目录结构

```text
docker-hub/
├── .github/
│   ├── actions/
│   │   └── report/
│   │       └── action.yml          # 公共上报逻辑
│   └── workflows/
│       ├── workjilu.yml
│       ├── render-songloft.yml
│       ├── project-c.yml.example   # 新项目模板(不会运行)
│       └── sync-readme.yml
├── packages-meta/                  # 自动生成
│   ├── workjilu.json
│   └── render-songloft.json
├── workjilu/
│   ├── web/
│   └── server/
├── render-Songloft/
│   ├── versions.env
│   └── Dockerfile
├── project-c/                      # 示例:新项目
│   └── Dockerfile
└── README.md
```

## 新增项目

1. 新建项目目录,例如 `project-c/`,放入 Dockerfile。
2. 把 `project-c.yml.example` 复制为 `project-c.yml`,替换其中的项目名。

工作流文件名必须是目录名的小写,包名和目录会据此自动识别。
