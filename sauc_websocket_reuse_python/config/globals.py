import os
import json
from datetime import datetime
now_time = str(datetime.now().strftime("%Y-%m-%d_%H:%M:%S"))

# 运行限制
RUN_TIME = int(os.getenv("run_time", 1)) # 分钟
MAX_THREAD_NUM = int(os.getenv("thread_num", 10))    # 并发数
LOG_LEVEL = os.getenv("log_level", "INFO")
SENCE = os.getenv("sence", "batch") # batch: 连接复用，请求指定数量数据。normal：连接不复用，请求指定数量数据。time：连接不复用，请求指定时间，数据随机
CASE_NUM = int(os.getenv("case_num", 1))    # case数
MAX_ROUND = int(os.getenv("max_round", 2)) # 每次会话最大轮次，**实时通话专用**
SAVE_LOG = int(os.getenv("save_log", 0))    # 保存log到文件
ERR_NUM = int(os.getenv("err_num", 500))    # 错误达到指定数量，退出
# 阈值设置
THRESHOLD = float(os.getenv("threshold", 0.9))
DURATION_THRESHOLD = float(os.getenv("duration_threshold", 0.15))
# 单向流式版本选择: v1\v3
VERSION = os.getenv("version", "v3")