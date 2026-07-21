"""
真实线格式抓取探针（方案3 - ground truth）。

patch SDK 的三个关键点，dump 出：
  - RA 响应原文（服务端公钥从这里取）
  - 会话 AES key + 服务端 RSA 公钥 PEM
  - 每个出站帧：明文 SAUC 二进制帧 + 加密后的信封 JSON（真实上线字节）
  - 每个入站帧：加密信封（服务端响应）+ 解密后的 SAUC 帧
供后续 Go 加密层逐字节对齐。
"""
import os
import json
import base64
import dataclasses
import traceback

import bytedance.jeddak_secure_channel as jsc
import bytedance.jeddak_secure_channel.ra as ra_mod
import bytedance.volcengine_aicc_sdk.asr_websocket_client as asr_mod
from bytedance.volcengine_aicc_sdk.aicc_client import AICCClient

HERE = os.path.dirname(os.path.abspath(__file__))
CAP = os.path.join(HERE, "capture")
os.makedirs(CAP, exist_ok=True)

stats = {"out": 0, "in": 0}


def dump(path, data):
    try:
        if isinstance(data, str):
            data = data.encode("utf-8")
        with open(path, "wb") as f:
            f.write(data)
    except Exception as e:
        print("[capture] dump failed", path, e)


# ---------- 1) patch RA：抓请求参数 + 响应原文 ----------
_orig_attest_local = ra_mod.attest_server_local


def patched_attest_server_local(token, config, nonce=None):
    try:
        cfg = {
            "ra_url": getattr(config, "ra_url", None),
            "auth_token": getattr(config, "auth_token", None),
            "ra_service_name": getattr(config, "ra_service_name", None),
            "ra_policy_id": getattr(config, "ra_policy_id", None),
            "ra_key_negotiation": getattr(config, "ra_key_negotiation", None),
            "bytedance_top_info": getattr(config, "bytedance_top_info", None),
        }
        dump(os.path.join(CAP, "ra_request_config.json"), json.dumps(cfg, ensure_ascii=False, indent=2, default=str))
        dump(os.path.join(CAP, "ra_nonce.txt"), nonce or "")
    except Exception as e:
        print("[capture] ra pre-dump failed", e)

    resp = _orig_attest_local(token, config, nonce)

    try:
        dump(os.path.join(CAP, "ra_response_status.txt"), str(getattr(resp, "status_code", "?")))
        dump(os.path.join(CAP, "ra_response_raw.json"), getattr(resp, "content", b""))
    except Exception as e:
        print("[capture] ra post-dump failed", e)
    return resp


ra_mod.attest_server_local = patched_attest_server_local


# ---------- 2) patch _SessionContext：抓每帧明文 + 加密信封 ----------
_Session = asr_mod._SessionContext
_orig_encode = _Session.encode_outbound_frame
_orig_decode = _Session.decode_inbound_frame


def patched_encode_outbound_frame(self, payload):
    out = _orig_encode(self, payload)
    try:
        i = stats["out"]
        stats["out"] += 1
        dump(os.path.join(CAP, f"outbound_{i:03d}_plaintext_saoc.bin"), payload)
        dump(os.path.join(CAP, f"outbound_{i:03d}_envelope_wire.json"), out)

        # 首帧附带：会话 AES key + 服务端 RSA 公钥 PEM
        if i == 0:
            try:
                dump(os.path.join(CAP, "aes_key.hex"), self.aes_key.key.hex())
            except Exception as e:
                print("[capture] aes_key dump failed", e)
            try:
                sk = self.client.jsc_client.session_key
                pem = sk.server_public_key.public_pem()
                dump(os.path.join(CAP, "server_pubkey.pem"), pem)
            except Exception as e:
                print("[capture] pubkey dump failed", e)

        # 解析首两帧信封结构，方便肉眼核对
        if i < 2:
            try:
                env = json.loads(out if isinstance(out, str) else out.decode("utf-8"))
                summary = {k: (f"b64 len={len(v)}" if isinstance(v, str) else v) for k, v in env.items()}
                dump(os.path.join(CAP, f"outbound_{i:03d}_envelope_summary.json"),
                     json.dumps(summary, ensure_ascii=False, indent=2))
            except Exception:
                pass
    except Exception as e:
        print("[capture] encode dump failed", e)
    return out


def patched_decode_inbound_frame(self, payload):
    plain = _orig_decode(self, payload)
    try:
        i = stats["in"]
        stats["in"] += 1
        dump(os.path.join(CAP, f"inbound_{i:03d}_encrypted_wire.bin"), payload)
        dump(os.path.join(CAP, f"inbound_{i:03d}_decrypted_saoc.bin"), plain)
    except Exception as e:
        print("[capture] decode dump failed", e)
    return plain


_Session.encode_outbound_frame = patched_encode_outbound_frame
_Session.decode_inbound_frame = patched_decode_inbound_frame


# ---------- 3) 跑一次真实识别 ----------
BASE_URL = "wss://sd77a0f4ummt3i4vnems0.apigateway-cn-beijing.volceapi.com/api/v3"
ENDPOINT = "ep-20260605134154-mzz1m3s"
API_KEY = "1f289444-cd5a-4dcc-bd0d-ea05b8d9e5cf"
AUDIO = os.path.join(HERE, "converted.wav")


def main():
    print("== create AICC client (会触发 RA) ==")
    client = AICCClient(base_url=BASE_URL, api_key=API_KEY, endpoint=ENDPOINT)
    asr_ws = client.get_llm_instance("asr-ws")

    # dump jsc 配置（确认 ra_url / 服务名 / policy）
    try:
        cfg = asr_ws.jsc_client.config
        dump(os.path.join(CAP, "jsc_client_config.json"),
             json.dumps(dataclasses.asdict(cfg), ensure_ascii=False, indent=2, default=str))
    except Exception as e:
        print("[capture] jsc config dump failed", e)

    print("== execute (真实识别) ==")
    results = []
    for resp in asr_ws.execute(AUDIO):
        results.append(resp.to_dict())

    dump(os.path.join(CAP, "responses.json"),
         json.dumps(results, ensure_ascii=False, indent=2))

    print(f"== done: outbound frames={stats['out']}, inbound frames={stats['in']}, responses={len(results)} ==")
    # 打印最后一条识别文本，肉眼确认真跑通了
    for r in results[-3:]:
        pm = r.get("payload_msg") or {}
        res = (pm.get("result") or {})
        print("  text:", res.get("text"), "| is_last:", r.get("is_last_package"), "| code:", r.get("code"))


if __name__ == "__main__":
    try:
        main()
    except Exception:
        traceback.print_exc()
        dump(os.path.join(CAP, "error.txt"), traceback.format_exc())
