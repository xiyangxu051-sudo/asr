from websockets.exceptions import InvalidStatusCode
from websockets.legacy.client import WebSocketClientProtocol


class DebugProtocol(WebSocketClientProtocol):
    """自定义协议类，用于捕获握手失败时的HTTP响应体"""
    response_body = None
    
    async def handshake(self, *args, **kwargs):
        try:
            # 执行原始握手逻辑
            return await super().handshake(*args, **kwargs)
        except InvalidStatusCode as e:
            # 尝试读取响应体
            try:
                # 从底层transport读取剩余数据
                if self.reader._buffer:
                    self.response_body = self.reader._buffer.decode('utf-8')
                    e.response_body = self.response_body
            except Exception as read_error:
                print(f"读取响应体失败: {read_error}")
            raise e  # 重新抛出原始异常，保留错误处理流程