# render-stack(Render 免费层版)

在 **Render 免费层**上运行 **Slash** 和 **Songloft**,用一个 Go 启动器管理。
**这是一个独立的新项目,不要和 nibrun 版混在一起**:这里没有 Cron、没有 `scratch` 镜像、没有按需启动,所有项目启动时一起运行;解决“休眠或重启后数据丢失”的办法是 **Litestream + Backblaze B2**。

## 目录

1. [仓库文件与双下划线命名](#仓库文件与双下划线命名)
2. [工作原理](#工作原理)
3. [部署步骤](#部署步骤)
4. [环境变量](#环境变量)
5. [地址、路径和端口占用](#地址路径和端口占用)
6. [部署后验证清单](#部署后验证清单)
7. [增加项目 C](#增加项目-c)
8. [数据与限制](#数据与限制)
9. [排查](#排查)
10. [手动恢复和回滚](#手动恢复和回滚)

---

## 仓库文件与双下划线命名

为了方便在网页上手动上传,仓库里的文件是**平铺**的。文件名里的 `__`(**双下划线**,即连续两个下划线字符)在构建镜像时会被还原成文件夹分隔符 `/`。

| 仓库里的文件 | 构建后在镜像里的位置 | 说明 |
| --- | --- | --- |
| `launcher__main.go` | `launcher/main.go` | 启动器源码(`launcher` 后面是双下划线) |
| `launcher__go.mod` | `launcher/go.mod` | 启动器的 Go 模块文件(`launcher` 后面是双下划线) |
| `config__projects.json` | `config/projects.json` | 项目配置(`config` 后面是双下划线) |
| `Dockerfile` | 构建说明 | 文件名不含双下划线,不处理 |
| `versions.env` | 各程序的版本 | 文件名不含双下划线,不处理 |
| `README.md` | 本文件 | 不处理 |
| `.github/workflows/docker.yml` | 自动构建并推送镜像到 GitHub 的工作流 | 位置固定,不能改名,也不能平铺 |

* 凡是文件名里含**双下划线**的文件,都会被还原成文件夹路径,例如 `a__b__c.txt` 会变成 `a/b/c.txt`。
* 不要手动上传文件名带双下划线的无关文件(如 macOS 压缩包里的 `__MACOSX`),它们会被当成路径还原,可能让构建失败。
* `.github` 是隐藏文件夹,网页拖拽上传有时会漏掉。可以用 “Add file → Create new file”,文件名输入 `.github/workflows/docker.yml`。

---

## 工作原理

Render 免费层:15 分钟没有外部请求就休眠,再唤醒约 1 分钟;**文件系统是临时的,重新部署、重启、休眠都会清空**;不能挂持久磁盘。所以数据库不能只放在本地。

启动器的启动顺序:

1. **检查**环境变量和配置。
2. **恢复数据库**:对每个数据库,先问对象存储(B2)里有没有备份,有就恢复到本地。
   * 有备份但读取失败(网络不通、密钥错了):重试,仍失败就**退出,不启动任何项目**。这是故意的:否则项目会用空数据启动,再把空数据复制上去,覆盖掉好的备份。
   * 对象存储里还没有备份(第一次部署):安静跳过,项目以空数据启动。
3. **启动项目**:Songloft、Slash(还有你以后加的项目)。
4. **启动 Litestream**:持续把 SQLite 数据库的变化复制到 B2。数据库文件要等项目启动后才会出现,出现后自动纳入复制。
5. **对外服务**:按路径把请求转发给各项目。`/__health` 由启动器自己回答,不碰任何项目。

收到停止信号(重启、重新部署)时:先停项目,再让 Litestream 做最后一次同步,然后退出,全程控制在 30 秒内。

**为什么休眠本身不会丢数据:** 最后一次外部请求之后,进程还会活 15 分钟,Litestream 默认大约每秒同步一次,休眠前早已同步完。真正有风险的是**没有 15 分钟缓冲的情况**:重新部署、手动重启、程序崩溃、平台维护,最多丢最后几秒的改动。

---

## 部署步骤

### 一、Backblaze B2

(界面名称可能有变化,以官网为准。)

1. 登录 B2,创建一个**私有**桶(Private),名字全局唯一,例如 `my-render-stack`。
2. 在 App Keys 里新建一个**只限这个桶**的应用密钥,权限选 **Read and Write**。创建后会显示 `keyID` 和 `applicationKey`,**applicationKey 只显示一次**,马上保存。
3. 在桶的详情里找到 S3 端点,形如 `s3.us-west-004.backblazeb2.com`,其中 `us-west-004` 就是区域。

对应关系:

| 环境变量 | 填什么 |
| --- | --- |
| `S3_ENDPOINT` | `https://s3.us-west-004.backblazeb2.com`(换成你的区域,**要带 https://**) |
| `S3_REGION` | `us-west-004`(与端点里的区域相同) |
| `S3_BUCKET` | 桶名 |
| `S3_ACCESS_KEY_ID` | B2 的 `keyID` |
| `S3_SECRET_ACCESS_KEY` | B2 的 `applicationKey` |

### 二、GitHub

1. 把本仓库所有文件(包括 `.github`)推送到 GitHub 的 `main` 分支。
2. 等 Actions 里的 `docker部署` 任务变绿。构建时会运行 `launcher -check`,配置有问题会直接失败。
3. 在 GitHub 的 Packages 里把镜像设为 **Public**(或在 Render 里配置拉取凭证)。

### 三、Render

1. New → **Web Service** → 选择 **Existing Image**。
2. 镜像地址填 `ghcr.io/用户名/仓库名:latest`,或带 `@sha256:...` 的固定摘要(用摘要时,换新镜像必须手动改摘要)。
3. Instance Type 选 **Free**。区域尽量选离 B2 近的。
4. 环境变量:见下一节。
5. 在 Advanced 里把 **Health Check Path** 设为 `/__health`。
6. 创建服务。

---

## 环境变量

| 变量 | 必填 | 说明 |
| --- | --- | --- |
| `ADMIN_USERNAME` | 否,默认 `admin` | Songloft 的登录用户名 |
| `ADMIN_PASSWORD` | **是**,至少 8 位 | Songloft 的登录密码 |
| `S3_ENDPOINT` | **是** | 见上表 |
| `S3_REGION` | **是** | 见上表 |
| `S3_BUCKET` | **是** | 见上表 |
| `S3_ACCESS_KEY_ID` | **是** | 见上表 |
| `S3_SECRET_ACCESS_KEY` | **是** | 见上表 |
| `S3_PATH_PREFIX` | 否 | 桶里的存放目录,默认 `render-stack`。同一个桶给多个应用用时,每个应用用不同的值 |
| `PORT` | 否 | Render 自动设置,不用管 |

**项目独有变量的前缀规则:** 项目独有的变量写成 `项目名大写_原变量名`(项目名里的 `-` 换成 `_`),启动器去掉前缀再交给项目。例如在 Render 里设置 `PROJECTC_DATABASE_URL`,项目 C 收到的是 `DATABASE_URL`。这样两个项目都需要数据库连接串时不会重名。Slash 自己用的是 `SLASH_` 开头的变量,所以配置里把它的 `envPrefix` 设成了空,不做转换。

**安全:** `S3_*` 等密钥只给 Litestream 用,**不会**传给 Songloft、Slash 这些项目。

---

## 地址、路径和端口占用

| 地址 | 项目 |
| --- | --- |
| `/` | Slash |
| `/music/` | Songloft(登录用 `ADMIN_USERNAME` / `ADMIN_PASSWORD`) |
| `/__health` | 启动器自己的健康检查,不唤醒、不影响任何项目 |

**Slash 占用的路径**(新项目和以后的路径不能与它们冲突):`/`(仅精确匹配)、`/assets/`、`/logo.svg`、`/s/`、`/c/`、`/api`、`/auth`、`/shortcuts`、`/collections`、`/shortcut/`、`/setting/`、以 `/slash.api.v1.` 开头的所有路径。

| 端口 | 谁占用 |
| --- | --- |
| `10000`(Render 通过 `PORT` 指定) | 启动器,对外入口 |
| `14580` | Songloft,仅容器内部 |
| `14610` | Slash,仅容器内部 |
| `14620` 起 | 新项目从这里取,不要重复 |

数据文件夹:`/app/data/songloft/`、`/app/data/slash/`(以项目名命名,新项目的名字不能重复)。

---

## 部署后验证清单

1. 日志里依次出现:`[restore] … 在对象存储里还没有备份,将以空数据启动`(第一次)→ `[launcher] 启动 songloft`、`启动 slash` → `[litestream] 开始复制 2 个数据库` → `[launcher] 就绪`。
2. 打开 `https://你的服务名.onrender.com/` 应该是 Slash;`/music/` 是 Songloft。
3. 在 Slash 里创建一个短链接,在 Songloft 里创建一个歌单,等约 10 秒。
4. 到 B2 控制台浏览文件,应该能看到 `render-stack/slash/…` 和 `render-stack/songloft/…` 两个目录。
5. 在 Render 里点 **Manual Deploy → Restart service**(会清空磁盘,相当于休眠后唤醒)。日志里应出现 `[restore] … 就绪(N 字节)`,短链接和歌单都还在。
6. (可选)在 Render 里故意把 `S3_SECRET_ACCESS_KEY` 改错一次:服务应该**拒绝启动**并反复提示恢复失败,而不是用空数据启动。验证完改回来。

---

## 增加项目 C

**不需要改 `launcher__main.go`。** 要改的只有四处,每处在文件里都留了带注释的示例(搜索“项目 C”):

### 第 1 步:`versions.env`
加一行版本:程序有发布包就写 `C_VERSION=v1.2.3`;从官方镜像取程序就写 `C_IMAGE=某镜像:版本`。

### 第 2 步:`Dockerfile`(三处注释示例,按情况取消注释)
* **程序有发布包**:取消 `downloads` 阶段里 `ARG C_VERSION` 和 `RUN … curl …` 那几行,改成真实的下载地址和文件名。
* **从官方镜像取程序**:取消顶部的 `ARG C_IMAGE`、`FROM ${C_IMAGE} AS project-c`,以及最终阶段里的 `COPY --from=project-c …` 一行。注意镜像要是 Alpine 兼容的,或者程序是静态编译的。
* **需要运行环境**:最终阶段是 Alpine,直接加 `apk add --no-cache nodejs`(或 `python3`、`openjdk17-jre` 等)即可。
* 程序最终必须放在 `/app/apps/项目名/项目名`(或在配置里用 `bin` 指定别的文件名)。

### 第 3 步:`config__projects.json`
把里面 `enabled` 为 `false` 的示例 `project-c` 改成真实配置,并把 `enabled` 改成 `true`:

| 字段 | 说明 |
| --- | --- |
| `name` | 项目名,小写字母、数字、`-`。也是数据文件夹名 `/app/data/<name>/`,不能与已有的重复 |
| `enabled` | `true` 才会启动;`false` 完全忽略 |
| `port` | 项目只在容器内部监听的端口,从 `14620` 起,**不能和已有项目重复** |
| `route` | 对外路径,见下面“路径怎么选” |
| `routes` | 额外路径(项目有多个固定路径时) |
| `stripPrefix` | `true` = 转发前去掉 `route` 前缀(项目自己不认路径前缀时用) |
| `bin` | 程序文件名,默认与 `name` 相同 |
| `args` | 启动参数,里面的 `${DATA}` 会展开成数据目录 |
| `env` | 只给这个项目设置的环境变量,优先级最高(也用来固定它自己的端口) |
| `requireEnv` | 必须设置的环境变量及最小长度。写 Render 里的名字(带前缀),缺了就拒绝启动并说明缺哪个 |
| `envPrefix` | 默认是“项目名大写_”;设成 `""` 表示不做前缀转换 |
| `dirs` | 启动前要创建的文件夹,相对 `/app/data/<name>/` |
| `databases` | **需要持续备份的 SQLite 文件**,相对 `/app/data/<name>/`。写在这里才会被 Litestream 备份 |

**路径怎么选:**

* 项目支持路径前缀(如 `BASE_PATH`、`baseURL`):`route` 填 `/c-app`,并把项目自己的设置也成 `/c-app`。
* 项目的网页用相对路径、但服务端不认前缀:`route` 填 `/c-app`,加 `"stripPrefix": true`。
* 只写 `/c-app` 会匹配该前缀下的所有路径;`=/xxx` 只匹配这一个路径;`~/xxx` 是原样前缀(后面不要求是 `/`,如 `~/slash.api.v1.`);`/` 是兜底,匹配所有。
* **项目只能放在根路径、网页资源和接口都写死在 `/` 下的**,放不进来(会和 Slash 抢路径)。这种项目建议在 Render 上单独建一个服务。
* 匹配顺序:精确匹配最优先,其次路径越长越优先,`/` 最后。

### 第 4 步:`README.md`
把新项目的路径、端口、数据文件夹名补进上面的表格。

### 提交后
构建时 `launcher -check` 会检查:端口或路径重复、项目名不合法、找不到程序、数据库路径写成了 `..` 或绝对路径、不同项目的数据库备份路径冲突。通过后再部署。

### 项目 C 的数据只有一部分能备份
* **SQLite 数据库**:写进 `databases` 就能持续备份和恢复。
* **项目用 PostgreSQL**:用带前缀的环境变量传外部数据库的连接串(`PROJECTC_DATABASE_URL`),数据本来就不在本地。
* **普通文件**(上传的图片、音乐等):**不会备份**,休眠后会丢。
* **项目需要 MySQL、Redis 等自带数据库服务器的**:不适合放进来。
* 内存:Render 免费层 512 MB。目前 Litestream 约 45 MB、Songloft 约 47 MB、启动器约 8 MB,再加上 Slash 和新项目,要自己留意总量。

---

## 数据与限制

* **音乐文件不会保留。** Songloft 的 `music/` 文件夹在 Render 上是空的,休眠或重启后又会清空。数据库(账号、歌单、设置)会备份,但本地音乐不会。如果要在 Render 上播放本地音乐,需要另外做“启动时从对象存储拉取”,这个版本没有做。
* **封面缓存和插件数据不备份**,重新扫描后会重建。
* **休眠后的唤醒时间** = Render 约 1 分钟 + 恢复数据库(数据库很小时是几秒)。免费实例只有 0.1 CPU,启动会比较慢。
* **同时只能有一个实例写同一个备份。** 重新部署时,新旧实例可能短暂同时运行,同时往 B2 写会冲突。**部署前最好先在 Render 控制台点 Suspend(暂停)**,部署后再恢复。
* **B2 的请求次数有免费额度。** Litestream 持续同步会产生请求,我没算过月用量。上线后在 B2 的用量页看一下,必要时在配置里降低同步频率。
* **Litestream 保留策略**用默认值。需要更长的历史保留,可以在 B2 桶上开启文件版本保留。
* **第一次部署时 B2 连不上也会拒绝启动**(分不清是“还没有备份”还是“读取失败”),先把 B2 的配置填对。

---

## 排查

| 日志里看到 | 含义和处理 |
| --- | --- |
| `缺少环境变量:…` | 按提示补上,重新部署 |
| `[restore] 恢复 … 失败(第 N/5 次)` 最终 `已停止启动` | 对象存储连不上或密钥不对。检查 `S3_ENDPOINT`(是否带 `https://`)、`S3_REGION`、`S3_BUCKET`、密钥;确认应用密钥限定的桶和权限是 Read and Write |
| `配置错误: …` | 配置文件有问题,按提示改 |
| `项目 xxx 退出,整体重启` | 某个项目崩了,往上看它自己的日志 |
| `[litestream] 进程退出` 后自动重启 | Litestream 出错,看它前面的报错(常见是对象存储的权限或网络) |
| 页面一直是 `502` | 项目还没启动好,等它监听端口;超过 90 秒会自动退出重启 |

**B2 是 S3 兼容接口,我没有在真实的 B2 上测试**(见下面“我测过什么”)。如果连接 B2 时 Litestream 报签名或头部相关的错误,先运行 `litestream doctor` 检查区域配置,再把完整报错发出来排查。

---

## 手动恢复和回滚

在自己的电脑上安装 Litestream,新建一个配置文件 `ls.yml`(内容和下面一致,密钥用环境变量 `LITESTREAM_ACCESS_KEY_ID` 和 `LITESTREAM_SECRET_ACCESS_KEY` 传入):

```yaml
dbs:
  - path: /tmp/slash_prod.db        # 路径随便写,只用来匹配下面的配置
    replica:
      type: s3
      bucket: 你的桶名
      path: render-stack/slash/slash_prod.db   # S3_PATH_PREFIX/项目名/数据库文件名
      endpoint: https://s3.us-west-004.backblazeb2.com
      region: us-west-004
      force-path-style: true
      sign-payload: true
```

* 恢复最新版本:`litestream restore -config ls.yml -o ./slash_prod.db /tmp/slash_prod.db`
* 恢复到某个时间点:加 `-timestamp 2026-12-25T10:00:00Z`(UTC 时间)
* 在本机恢复出来的文件用于检查内容或迁移到别处。**不要手动往 Render 里放数据库文件**:正常情况下,服务每次重启都会自动从 B2 恢复最新版本。

---

## 我测过什么、没测什么

**用本地 S3 兼容服务(rclone)、Songloft 真实程序、会写 SQLite 的 Slash 替身测过:**

* 第一次部署(空桶)能正常启动,路由正确,数据库开始复制。
* SIGTERM 后清空本地磁盘再启动:Songloft 的歌单、Slash 的记录都能恢复。
* 关闭前一刻的写入也能保住(最后一次同步)。
* 对象存储连不上、密钥错了:拒绝启动,不启动任何项目,不产生本地数据库。
* 缺少环境变量:明确提示缺哪个。
* 以普通用户(与镜像里的 `app` 用户一致)运行正常。
* 配置检查能拦住端口重复。

**没测的:** 真实的 B2、真实的 Render、真实的 Slash 程序(沙箱里拉不到它的镜像,用替身代替;它的数据库文件名 `slash_prod.db` 和 WAL 模式是我读它源码确认的)、Docker 构建本身。
