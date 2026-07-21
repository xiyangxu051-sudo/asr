import copy
import gzip
import os
import struct
import uuid
import re
import time
import websockets
import asyncio
import datetime
import json
import logging
from websockets.exceptions import InvalidStatusCode

from base.Debug import *
from config.message import *
from config.log import *
from config.events import *
from modules.parse_recv import ParseBase


class ProtocolVersion:
    V1 = 0b0001

class MessageType:
    CLIENT_FULL_REQUEST = 0b0001
    CLIENT_AUDIO_ONLY_REQUEST = 0b0010
    SERVER_FULL_RESPONSE = 0b1001
    SERVER_ERROR_RESPONSE = 0b1111

class SerializationType:
    NO_SERIALIZATION = 0b0000
    JSON = 0b0001

class CompressionType:
    GZIP = 0b0001

class AsrRequestHeader:
    def __init__(self):
        self.message_type = MessageType.CLIENT_FULL_REQUEST
        self.message_type_specific_flags = 0b0100
        self.serialization_type = SerializationType.JSON
        self.compression_type = CompressionType.GZIP
        self.reserved_data = bytes([0x00])

    def with_message_type(self, message_type: int) -> 'AsrRequestHeader':
        self.message_type = message_type
        return self

    def with_message_type_specific_flags(self, flags: int) -> 'AsrRequestHeader':
        self.message_type_specific_flags = flags
        return self

    def with_serialization_type(self, serialization_type: int) -> 'AsrRequestHeader':
        self.serialization_type = serialization_type
        return self

    def with_compression_type(self, compression_type: int) -> 'AsrRequestHeader':
        self.compression_type = compression_type
        return self

    def with_reserved_data(self, reserved_data: bytes) -> 'AsrRequestHeader':
        self.reserved_data = reserved_data
        return self

    def to_bytes(self) -> bytes:
        header = bytearray()
        header.append((ProtocolVersion.V1 << 4) | 1)
        header.append((self.message_type << 4) | self.message_type_specific_flags)
        header.append((self.serialization_type << 4) | self.compression_type)
        header.extend(self.reserved_data)
        return bytes(header)

    @staticmethod
    def default_header() -> 'AsrRequestHeader':
        return AsrRequestHeader()


def generate_header(
        version=PROTOCOL_VERSION,
        message_type=CLIENT_FULL_REQUEST,
        message_type_specific_flags=MSG_WITH_EVENT,
        serial_method=JSON,
        compression_type=0b0001,
        reserved_data=0x00
):
    header = bytearray()
    header.append((version << 4) | DEFAULT_HEADER_SIZE)
    header.append((message_type << 4) | message_type_specific_flags)
    header.append((serial_method << 4) | compression_type)
    header.append(reserved_data)

    return header

def new_audio_only_request(header, segment: bytes):
    header = generate_header()
    request = bytearray()
    request.extend(header)

    compressed_segment = gzip.compress(segment)
    request.extend(struct.pack('>I', len(compressed_segment)))
    request.extend(compressed_segment)

    return bytes(request)
def get_websocket_version():
    return websockets.__version__

def split_audio(data: bytes, segment_size: int):
    if segment_size <= 0:
        return []

    segments = []
    for i in range(0, len(data), segment_size):
        end = i + segment_size
        if end > len(data):
            end = len(data)
        segments.append(data[i:end])
    return segments


class Saucv3WsClient():
    def __init__(self, api_url, headers, request=None, chunk_text=4, log_level=logging.INFO, **kwargs):
        self.api_url = api_url
        self.headers = headers
        self.request = request
        self.namespace = request["namespace"]
        self.chunk_text = chunk_text
        self.session_id = None
        self._current_event = None
        self._finished_num = 0
        self.ws = None
        self.log_id = None
        self._logger, _ = get_logger("TTSv3WsClient", log_level)
        self.session_id = None
        self.full_msg = {
            "logid": None,
            "result": [],
            "error": None
        }
        self.single_msg = {}


    async def ws_client(self) -> WebSocketClientProtocol:
        '''
        建立 WebSocket 连接
        '''
        connect_timestamp_ns = time.time_ns()
        try:
            # 获取 websocket 版本
            version = tuple(map(int, get_websocket_version().split('.')))

            # 根据websocket版本设置参数, 老版本的websocket header参数会不同
            if version < (11, 0):  # 假设 11.0 版本前后参数名不同
                connect_kwargs = {
                    "uri": self.api_url,
                    "extra_headers": self.headers
                }
                self.ws = await websockets.connect(**connect_kwargs, max_size=1000000000, ping_interval=None)
                self.log_id = self.ws.response_headers["X-Tt-Logid"]
            else:
                connect_kwargs = {
                    "uri": self.api_url,
                    "additional_headers": self.headers
                }
                self.ws = await websockets.connect(**connect_kwargs, max_size=1000000000, ping_interval=None)
                self.log_id = self.ws.response.headers["X-Tt-Logid"]

            self.full_msg["logid"] = self.log_id
            self._logger.info(f"logid: {self.log_id}")
        except InvalidStatusCode as e:
            self.full_msg["logid"] = e.headers["X-Tt-Logid"]
            if hasattr(e, 'response_body'):
                raise RuntimeError(f"Failed to connect: {str(e.response_body)}")
        except Exception as e:
            raise RuntimeError(f"Failed to connect: {str(e.args)}")
        self.full_msg["connect_time_ms"] = (time.time_ns() - connect_timestamp_ns) / 1e6
        self._logger.info(f"ws Connected")


    async def receive_msg(self, _requestLen = 1, expect_event: Event = None):
        _first_bytes = True
        _bytes = bytes()
        full_bytes = []
        parse_time_all = 0
        payload_msgs = []
        while True:
            try:
                try:
                    response = await asyncio.wait_for(self.ws.recv(decode= False), 30)  # 如果超过30s没有recv会报错asyncio.TimeoutError
                except asyncio.TimeoutError:
                    raise asyncio.TimeoutError("timeout")
                pb = ParseBase(response, self._logger)
                pb.raise_err()
                msg, parse_time = pb.v3()
                self._current_event = msg["event"]
                    
                if msg["event"] == SessionFinished.key:
                    cost_time_ms = (time.time_ns() - self.send_text_timestamp_ns - parse_time_all) / 1e6
                    self.single_msg["cost_time_ms"] = cost_time_ms
                    self._logger.info(f"delay record: Cost time {cost_time_ms}ms")
                    self.single_msg["payload_msgs"] = payload_msgs
                    self.single_msg["session_id"] = msg["session_id"]
                    if len(full_bytes) == 0:
                        raise RuntimeError(f"Data empty")
                    self.single_msg["audio_bytes"] = full_bytes
                    self._finished_num += 1
                    self._logger.info(f"{_requestLen} request, {self._finished_num} received")
                    break
                
                if expect_event:
                    if msg["event"] == expect_event.key:
                        break 
            except Exception as e:
                    raise RuntimeError(f"Failed to receive message: {str(e)}")
    

    def _request(self, event: Event = None):
        request_bytes = bytearray(generate_header())
        event_byte = event.key.to_bytes(4, 'big')
        request_bytes.extend(event_byte)
        request = copy.deepcopy(self.request)
        if event in [StartConnection, FinishConnection]:
            pass
        else:
            session_id_byte = self.session_id.encode('utf-8')
            session_id_size_byte = len(session_id_byte).to_bytes(4, 'big')
            request_bytes.extend(session_id_size_byte)
            request_bytes.extend(session_id_byte)
        payload_bytes = json.dumps(request).encode('utf-8')
        compressed_payload = gzip.compress(payload_bytes)
        payload_size = len(compressed_payload)
        request_bytes.extend(struct.pack('>I', payload_size))
        request_bytes.extend(compressed_payload)
        return request_bytes
    

    async def send_msg(self, event: Event = None):
        request_bytes = self._request(event)
        await self.ws.send(request_bytes)

    async def start_connection(self):
        await self.send_msg(event=StartConnection)
        await self.receive_msg(expect_event=ConnectionStarted)

    async def finish_connection(self):
        await self.send_msg(event=FinishConnection)
        await self.receive_msg(expect_event=ConnectionFinished)

    async def start_session(self):
        self.session_id = str(uuid.uuid4())
        self.single_msg["session_id"] = self.session_id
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
                "enable_nonstream": False,
                "txt_expire_time": 500,
                "end_window_size": 300,
            }
        }
        payload_bytes = json.dumps(payload).encode('utf-8')
        compressed_payload = gzip.compress(payload_bytes)
        payload_size = len(compressed_payload)
        request = bytearray()
        request.extend(AsrRequestHeader.default_header().to_bytes())
        event_byte = StartSession.key.to_bytes(4, 'big')
        request.extend(event_byte)
        session_id_byte = self.session_id.encode('utf-8')
        session_id_size_byte = len(session_id_byte).to_bytes(4, 'big')
        request.extend(session_id_size_byte)
        request.extend(session_id_byte)
        request.extend(struct.pack('>I', payload_size))
        request.extend(compressed_payload)
        print(f"当前start_session发包时间：{datetime.now()}")
        await self.ws.send(request)
        await self.receive_msg(expect_event=SessionStarted)

    async def cancel_session(self):
        await self.send_msg(event=CancelSession)
        await self.receive_msg(expect_event=SessionCanceled)

    async def finish_session(self):
        print(f"当前finish_session发包时间：{datetime.now()}")
        await self.send_msg(event=FinishSession)
    
    def _reset(self):
        self.single_msg = {}

    async def execute(self, content, segment_size):
        try:
            await self.ws_client()
            await self.start_connection()
            start_time = time.time()

            while True:
                if time.time() - start_time > 43200:  # 12小时 = 43200秒
                    print("12小时已到，循环终止")
                    break
                else:
                    print(f"当前持续时间{time.time() - start_time}s")

                await self.start_session()

                audio_segments = split_audio(content, segment_size)
                total_segments = len(audio_segments)
                header = AsrRequestHeader.default_header()
                header.message_type = MessageType.CLIENT_AUDIO_ONLY_REQUEST

                send_index = 0
                recv_index = 0

                async def send_segments():
                    nonlocal send_index
                    for i, segment in enumerate(audio_segments):
                        send_index = i + 1
                        request = bytearray()
                        request.extend(header.to_bytes())
                        event_byte = TaskRquest.key.to_bytes(4, 'big')
                        request.extend(event_byte)
                        session_id_byte = self.session_id.encode('utf-8')
                        session_id_size_byte = len(session_id_byte).to_bytes(4, 'big')
                        request.extend(session_id_size_byte)
                        request.extend(session_id_byte)
                        compressed_segment = gzip.compress(segment)
                        request.extend(len(compressed_segment).to_bytes(4, "big"))
                        request.extend(compressed_segment)
                        print(f"[发送] 包索引 {send_index}/{total_segments} 时间：{datetime.now()}")
                        await self.ws.send(request)
                        await asyncio.sleep(0.2)  # 200ms间隔模拟实时流
                    await self.finish_session()

                async def receive_responses():
                    nonlocal recv_index
                    while True:
                        response = await asyncio.wait_for(self.ws.recv(), 30)
                        pb = ParseBase(response, self._logger)
                        msg, parse_time = pb.v3()
                        recv_index += 1
                        self._current_event = msg["event"]
                        print(f"[接收] 包索引 {recv_index} 时间：{datetime.now()} 事件：{self._current_event}")
                        if self._current_event == SessionFinished.key:
                            break

                await asyncio.gather(send_segments(), receive_responses())

        except Exception as e:
            self._logger.error(str(e))
            self.full_msg["error"] = str(e)
        finally:
            self._logger.info(f"logid: {self.log_id}")
            if self.ws and str(self.ws.state) not in ["State.CLOSED", "State.CLOSING"]:
                await self.finish_connection()
                await self.ws.close()
                self._logger.info("ws Closed")


    def execute_one(self, content,segment_size):
        asyncio.run(self.execute(content,segment_size))
        return self.full_msg


if __name__ == '__main__':
    pass
