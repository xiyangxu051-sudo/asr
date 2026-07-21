class Event:
    def __init__(self, key, value):
        self.key = key
        self.value = value

    def __str__(self):
        return self.value

    def __repr__(self):
        return self.value

StartConnection = Event(1, "StartConnection")
ConnectionStarted = Event(50, "ConnectionStarted")
ConnectionFailed = Event(50, "ConnectionFailed")
ConnectionFinished = Event(52, "ConnectionFinished")
StartSession = Event(100, "StartSession")
CancelSession = Event(101, "CancelSession")
SessionStarted = Event(150, "SessionStarted")
SessionCanceled = Event(151, "SessionCanceled")
SessionFinished = Event(152, "SessionFinished")
UsageResponse = Event(154, "UsageResponse")
FinishSession = Event(102, "FinishSession")
TaskRquest = Event(200, "TaskRquest")
SayHello = Event(300, "SayHello")
ASRInfo = Event(450, "ASRInfo")
ASRResponse = Event(451, "ASRResponse")
ASREnd = Event(459, "ASREnd")
GTAText = Event(500, "GTAText")
ChatResponse = Event(550, "ChatResponse")
TTSSentenceStart = Event(350, "TTSSentenceStart")
TTSSentenceEnd = Event(351, "TTSSentenceEnd")
TTSResponse = Event(352, "TTSResponse")
PodcastSpeaker = Event(360, "PodcastSpeaker")
PodcastTTSResponse = Event(361, "PodcastTTSResponse")
PodcastTTSRoundEnd = Event(362, "PodcastTTSRoundEnd")
TTSEnd = Event(359, "TTSEnd")
ChatEnd = Event(559, "ChatEnd")
FinishConnection = Event(2, "FinishConnection")
NoneEvent = Event(0, "NoneEvent")


EVENT_MAP = {
    1: StartConnection,
    2: FinishConnection,
    50: ConnectionStarted,
    51: ConnectionFailed,
    52: ConnectionFinished,
    100: StartSession,
    101: CancelSession,
    102: FinishSession,
    150: SessionStarted,
    151: SessionCanceled,
    152: SessionFinished,
    154: UsageResponse,
    200: TaskRquest,
    300: SayHello,
    350: TTSSentenceStart,
    351: TTSSentenceEnd,
    352: TTSResponse,
    360: PodcastSpeaker,
    361: PodcastTTSResponse,
    362: PodcastTTSRoundEnd,
    359: TTSEnd,
    450: ASRInfo,
    451: ASRResponse,
    459: ASREnd,
    500: GTAText,
    550: ChatResponse,
    559: ChatEnd,
    0: NoneEvent
}