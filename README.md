docker-hub/
│
├── .github/
│   └── workflows/
│       └── project-a.yml                  # 统一构建工作流，自动发现项目
│       └── project-b.yml                  # 统一构建工作流，自动发现项目
│       └── project-c.yml                  # 统一构建工作流，自动发现项目
│
├── project-a/
│   ├── project.yml                    # A 项目构建配置
│   └── Dockerfile                     # A 项目 Docker 构建文件
│
├── project-b/
│   ├── project.yml                    # B 项目构建配置
│   └── Dockerfile                     # B 项目 Docker 构建文件
│
├── project-c/
│   ├── project.yml                    # C 项目构建配置
│   └── Dockerfile                     # C 项目 Docker 构建文件
│
├── scripts/
│   ├── discover.sh                    # 自动发现项目
│   └── build.sh                       # 执行项目构建
│
├── README.md                          # 项目总说明及项目清单
└── LICENSE                            # 项目许可证（可选）
