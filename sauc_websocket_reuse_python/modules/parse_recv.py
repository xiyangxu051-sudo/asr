import time
import gzip
import json
from config.message import *
from config.events import *
from config.log import msg2log


class ParseBase:
    def __init__(self, res, logger) -> None:
        self.res = res
        self.protocol_version = res[0] >> 4
        self.header_size = res[0] & 0x0f
        self.message_type = res[1] >> 4
        self.message_type_specific_flags = res[1] & 0x0f
        self.serialization_method = res[2] >> 4
        self.message_compression = res[2] & 0x0f
        self.reserved = res[3]
        self.header_extensions = res[4:self.header_size * 4]
        self.content = res[self.header_size * 4:]
        self.logger = logger

        self.result = {}

    def raise_err(self):
        if isinstance(self.res, str):
            raise RuntimeError(self.res)
        if self.message_type == SERVER_ERROR_RESPONSE:
            code = self.as_bytes(0, 4)
            payload_size = self.as_bytes(4, 8)
            payload_msg = self.content[8:]
            if self.message_compression == GZIP:
                payload_msg = gzip.decompress(payload_msg)
            if isinstance(payload_msg, bytes):
                payload_msg = str(payload_msg, "utf-8")
            
            self.result["code"] = code
            self.result["payload_msg"] = payload_msg

            raise RuntimeError(json.dumps(self.result))
        
    
    def as_bytes(self, start = 0, end = 4, signed = False):
        return int.from_bytes(self.content[start: end], "big", signed=signed)
    

    def ser(self, payload_msg):
        if payload_msg is None:
            return None
        if self.message_compression == GZIP:
            payload_msg = gzip.decompress(payload_msg)
        if self.serialization_method == JSON:
            payload_msg = json.loads(str(payload_msg, "utf-8"))
        elif self.serialization_method != NO_SERIALIZATION:
            payload_msg = str(payload_msg, "utf-8")
        
        return payload_msg
    
    def v3(self):
        parse_s = time.perf_counter_ns()
        offset, payload_size = 0, 0
        event, payload_msg = 0, None
        if self.message_type in [SERVER_FULL_RESPONSE, SERVER_AUDIO]:
            if self.message_type_specific_flags == MSG_TYPE_EVENT_ASR_V3:
                event = self.as_bytes(0, 4)
                offset += 4
                session_id_size = self.as_bytes(offset, offset + 4)
                offset += 4
                session_id = self.content[offset: offset + session_id_size].decode("utf-8")    
                if event in [ConnectionStarted.key, ConnectionFinished.key]:
                    self.result['connect_id'] = session_id
                else:
                    self.result['session_id'] = session_id
                offset += session_id_size
                payload_size = self.as_bytes(offset, offset + 4)
                offset += 4
                payload_msg = self.content[offset:]
                payload_msg = self.ser(payload_msg)
        parse_time = time.perf_counter_ns() - parse_s

        self.result["event"] = event
        self.result["payload_msg"] = payload_msg
        self.result['payload_size'] = payload_size
        msg2log(self.result, self.logger)

        return self.result, parse_time
