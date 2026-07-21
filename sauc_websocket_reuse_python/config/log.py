import os
import logging
from config.events import *
from datetime import datetime
import sys
from config.path_config import OUTPUT_DIR
from config.globals import SAVE_LOG


def get_logger(name="Test", level="INFO", _save=SAVE_LOG):
    """获取一个logger
    
    Argos:
        name: logger名称
        level: log等级
        _save: 是否保存到文件
    """
    now_time = str(datetime.now().strftime("%Y-%m-%d_%H:%M:%S"))
    logger = logging.getLogger(name)
    logger.setLevel(level)
    log_file = ""
    if not logger.handlers:
        formatter = logging.Formatter('%(levelname)s %(asctime)s [%(name)s] - %(message)s')
        logging.basicConfig(level=level, format='%(levelname)s %(asctime)s [%(name)s] - %(message)s')
        if _save:
            log_file = f"{OUTPUT_DIR}/{name}_{now_time}.log"
            # 创建一个handler，用于写入日志文件
            fh = logging.FileHandler(log_file)
            fh.setLevel(level)  # 输出到file的log等级的开关
            fh.setFormatter(formatter)
            logger.addHandler(fh)

    return logger, log_file
        
    
def msg2log(msg, logger):
    try:
        key_value_pairs = []
        for key, _msg in msg.items():
            _msg = "(bytes)" if isinstance(_msg, bytes) else _msg
            _msg = f"{EVENT_MAP[_msg].value}({_msg})" if key == "event" else _msg
            key_value_pairs.append(f"{key}: {_msg}")
        logger.info("Receive " + ", ".join(key_value_pairs))
    except Exception as e:
        print(e.__traceback__.tb_lineno)
