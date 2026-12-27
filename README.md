在目录树后面补上 GHCR Packages 镜像对应说明即可（按你的要求用 `project-a`、`project-b` 举例）：

```text
docker-hub/
├── .github/
│   └── workflows/
│       ├── project-a.yml      # 项目 A 构建工作流
│       ├── project-b.yml      # 项目 B 构建工作流
│       └── project-c.yml      # 项目 C 构建工作流
├── project-a/
│   ├── project.yml            # A 项目构建配置
│   └── Dockerfile             # A 项目 Docker 构建文件
├── project-b/
│   ├── project.yml            # B 项目构建配置
│   └── Dockerfile             # B 项目 Docker 构建文件
├── project-c/
│   ├── project.yml            # C 项目构建配置
│   └── Dockerfile             # C 项目 Docker 构建文件
├── scripts/
│   ├── discover.sh            # 自动发现项目
│   └── build.sh               # 执行项目构建
├── README.md                  # 项目总说明及项目清单
└── LICENSE                    # 项目许可证（可选）
```

### Packages 镜像对应说明

当前仓库在 GitHub Packages (GHCR) 下的镜像包对应关系（示例以 `project-a`、`project-b` 代替）：

| 目录 / 项目 | GHCR 包名 | 拉取示例 |
| :--- | :--- | :--- |
| `project-a/` | `project-a` | `ghcr.io/<owner>/project-a:latest` |
| `project-b/` | `project-b` | `ghcr.io/<owner>/project-b:latest` |

* 说明：GHCR 包名按小写平级维护，不会在仓库名下再套一层子路径。
