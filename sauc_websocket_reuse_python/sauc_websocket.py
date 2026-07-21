import asyncio
import gzip
import os
import struct
import uuid
import subprocess
import argparse
from typing import Tuple
import logging

from base.Saucv3WsBase import Saucv3WsClient

api_url = "wss://openspeech.bytedance.com/api/v3/sauc/bigmodel_async"

# 配置日志
logging.basicConfig(
    level=logging.INFO,
    format='%(asctime)s - %(levelname)s - %(message)s',
    handlers=[
        logging.FileHandler('run.log'),
        logging.StreamHandler()
    ]
)
logger = logging.getLogger(__name__)

# 常量定义
DEFAULT_SAMPLE_RATE = 16000

class CommonUtils:
    @staticmethod
    def gzip_compress(data: bytes) -> bytes:
        return gzip.compress(data)

    @staticmethod
    def gzip_decompress(data: bytes) -> bytes:
        return gzip.decompress(data)

    @staticmethod
    def judge_wav(data: bytes) -> bool:
        if len(data) < 44:
            return False
        return data[:4] == b'RIFF' and data[8:12] == b'WAVE'

    @staticmethod
    def convert_wav_with_path(audio_path: str, sample_rate: int = DEFAULT_SAMPLE_RATE) -> bytes:
        try:
            cmd = [
                "ffmpeg", "-v", "quiet", "-y", "-i", audio_path,
                "-acodec", "pcm_s16le", "-ac", "1", "-ar", str(sample_rate),
                "-f", "wav", "-"
            ]
            result = subprocess.run(cmd, check=True, stdout=subprocess.PIPE, stderr=subprocess.PIPE)

            # 尝试删除原始文件
            try:
                os.remove(audio_path)
            except OSError as e:
                logger.warning(f"Failed to remove original file: {e}")

            return result.stdout
        except subprocess.CalledProcessError as e:
            logger.error(f"FFmpeg conversion failed: {e.stderr.decode()}")
            raise RuntimeError(f"Audio conversion failed: {e.stderr.decode()}")

    @staticmethod
    def read_wav_info(data: bytes) -> Tuple[int, int, int, int, bytes]:
        if len(data) < 44:
            raise ValueError("Invalid WAV file: too short")

        # 解析WAV头
        chunk_id = data[:4]
        if chunk_id != b'RIFF':
            raise ValueError("Invalid WAV file: not RIFF format")

        format_ = data[8:12]
        if format_ != b'WAVE':
            raise ValueError("Invalid WAV file: not WAVE format")

        # 解析fmt子块
        audio_format = struct.unpack('<H', data[20:22])[0]
        num_channels = struct.unpack('<H', data[22:24])[0]
        sample_rate = struct.unpack('<I', data[24:28])[0]
        bits_per_sample = struct.unpack('<H', data[34:36])[0]

        # 查找data子块
        pos = 36
        while pos < len(data) - 8:
            subchunk_id = data[pos:pos + 4]
            subchunk_size = struct.unpack('<I', data[pos + 4:pos + 8])[0]
            if subchunk_id == b'data':
                wave_data = data[pos + 8:pos + 8 + subchunk_size]
                return (
                    num_channels,
                    bits_per_sample // 8,
                    sample_rate,
                    subchunk_size // (num_channels * (bits_per_sample // 8)),
                    wave_data
                )
            pos += 8 + subchunk_size

        raise ValueError("Invalid WAV file: no data subchunk found")

def read_audio_data(file_path: str) -> bytes:
    try:
        with open(file_path, 'rb') as f:
            content = f.read()

        if not CommonUtils.judge_wav(content):
            logger.info("Converting audio to WAV format...")
            content = CommonUtils.convert_wav_with_path(file_path, DEFAULT_SAMPLE_RATE)

        return content
    except Exception as e:
        logger.error(f"Failed to read audio data: {e}")
        raise


def get_segment_size(content: bytes) -> int:
    try:
        channel_num, samp_width, frame_rate, _, _ = CommonUtils.read_wav_info(content)[:5]
        size_per_sec = channel_num * samp_width * frame_rate
        segment_size = size_per_sec * 200 // 1000
        return segment_size
    except Exception as e:
        logger.error(f"Failed to calculate segment size: {e}")
        raise

reqid = str(uuid.uuid4())
header = {
    "X-Api-Resource-Id":"volc.bigasr.sauc.duration",
    "X-Api-App-Id": "",
    "X-Api-Access-Key": "",
    "X-Api-Request-Id": reqid,
}

parser = argparse.ArgumentParser(description="ASR WebSocket Client")
parser.add_argument("--file", type=str, required=True, help="Audio file path")

args = parser.parse_args()
audio_path = args.file


payload = {
            "user": {
                "uid": "demo_uid"
            },
            "audio": {
                "format": "wav",
                "codec": "raw",
                "rate": 16000,
                "bits": 16,
                "channel": 1
            },
            "request": {
                "model_name": "bigmodel",
                "enable_itn": True,
                "enable_punc": True,
                "enable_ddc": True,
                "show_utterances": True,
                "enable_nonstream": False
            }
        }

req = {
    "namespace":"BidirectionalASR",
    "event":0,
    "req_params":payload
}

# 1. 读取音频文件
content = read_audio_data(audio_path)

# 2. 计算分段大小
segment_size = get_segment_size(content)

sauc_v3 = Saucv3WsClient(api_url=api_url, headers=header, request=req)
ret = asyncio.run(sauc_v3.execute(content, segment_size))
