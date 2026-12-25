# master plan

## wip
- 读文件加锁
- 指定port
- release增加version，aur判断此文件
- gitea镜像
- -t查询本地缓存增加清理，例如保留最近1000条

## short-term
- 重启改为signal
- 多source直接嵌套进列表
- 预留一个接口调用，获取重要信息
- 用代理爬词库
- use hash as cache file's name for long query
- json储存所有查过的单词最后访问时间
- 修复RemoveNotFound改写查不到名单时末尾不带换行，之后追加的词会粘在最后一行上
- jsonapi_s对部分中文词（银行、汽车、学校、老师）返回别的词的数据，目前靠input判定退回旧网页；若要把jsonapi_s改成首选，先查清范围或中文改用旧版jsonapi
- jsonapi_s后端跳过了柯林斯的交叉引用（如to be taken aback →see aback），可用headword和sees拼出来，与旧网页一致

## Long-term
- 引入多种查询源和词库，如stardict、bing等
- 增加远程服务端
- 增加多种主题，包含常见配色如Gruvbox/Molokai，仿照bat实现
- 离线词库周期更新
- 自动更新UA数据
- 加入词库设置，供选择词库大小

## low priority
- --update下载之后缓存，避免重复下载
- cli替换为cobra
- source数据 分为base-sourse & web-source
- 刷数据，去掉音标[]
- server增加信号处理，做一些善后处理like删除文件
- 检测配置保存时间变化的基础上再加上内容判断？
- not found list记录查询时间，超时删除
- not found和索引都加入服务端缓存，benchmark比较直接查本地和tcp通信的速度
- AUR收尾工作
- move default log to cache dir
- 调研 Windows 新版 coreutils 与 kd 的兼容性（pager、shell、路径和命令探测），视结果做针对性优化或在 README 中补充使用建议

## Risk
- 实际文件名 不改的时候的process_name，增加同时校验kd和当前文件名

## low priority
- (action) linux 386

## 写入release介绍

架构选择：
- 常用的64位Intel/AMD选择amd64
- 32位选择386
- Mac m1/2/3芯片选择arm64架构
- 注意区分amd64和arm64

如果没有你所使用的平台/架构，请提交issue反馈

如果下载受阻，请前往gitee备份页面


## Others

按这个顺序推进：

- 稳定 daemon、协议和测试；
- 完善 stdin、plain/json 输出和退出码；
- 增加 fish、zsh、bash、PowerShell completion；
- 增加 history 或生词本；
- 在本地数据浏览场景提供可选 fzf 集成；
- 最后再扩展 LLM source 和语言能力。
