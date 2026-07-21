# asr-websocket-connection-reuse-demo

This is Python SDK for asr-websocket-connection-reuse

This module works on Python versions:
> 3.10 and greater

install requirements:
> python -m pip install -r requirements.txt

install package:
> python -m pip install .

替换sauc_websocket.py文件中（131-132行）的key为你在控制台申请的真实数据:
    "X-Api-App-Id": "xxxxxxx",
    "X-Api-Access-Key": "xxxxxxxxxxxxxxxx"

使用示例：
python3 sauc_websocket.py --file /Users/bytedance/code/python/eng_ddc_itn.wav