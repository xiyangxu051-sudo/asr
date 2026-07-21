import json
import os

from bytedance.volcengine_aicc_sdk.aicc_client import AICCClient


# 常量定义
base_url = "wss://sd77a0f4ummt3i4vnems0.apigateway-cn-beijing.volceapi.com/api/v3"
endpoint = "ep-20260605134154-mzz1m3s"  # DEFAULT_RESOURCE_ID
api_key = "1f289444-cd5a-4dcc-bd0d-ea05b8d9e5cf"

# 音频文件使用脚本所在目录，避免依赖工作目录
audio_file = os.path.join(os.path.dirname(os.path.abspath(__file__)), "converted.wav")
# 接口响应结果输出文件
response_file = os.path.join(os.path.dirname(os.path.abspath(__file__)), "asr_response.json")


def run_demo_1() -> int:

    asr_ws_client = AICCClient(
        base_url=base_url,
        api_key=api_key,
        endpoint=endpoint,
    ).get_llm_instance("asr-ws")

    received_non_empty_result = False
    responses = []
    for response in asr_ws_client.execute(audio_file):
        payload_msg = response.payload_msg or {}
        responses.append(response.to_dict())

        result = payload_msg.get("result") or {}
        result_text = result.get("text")
        utterances = result.get("utterances") or []
        has_non_empty_utterance = any((utterance or {}).get("text") for utterance in utterances)
        if result_text or has_non_empty_utterance:
            received_non_empty_result = True

    # 把完整的接口响应结果写入文件，避免终端输出被截断
    with open(response_file, "w", encoding="utf-8") as f:
        json.dump(responses, f, ensure_ascii=False, indent=2)
    print(f"已写入 {len(responses)} 条响应到: {response_file}")

    return 0 if received_non_empty_result else 1


if __name__ == "__main__":
    ret = run_demo_1()
    print(ret)