from setuptools import setup, find_packages

setup(
    name="asr-websocket-connection-reuse-demo",
    version="0.1.0",
    description="WebSocket connection reuse",
    author="demo",
    author_email="demo@example.com",
    packages=find_packages(),
    install_requires=[
        "websockets>=15.0.1",
    ],
    python_requires=">=3.10",
    classifiers=[
        "Programming Language :: Python :: 3",
        "Programming Language :: Python :: 3.10",
        "Programming Language :: Python :: 3.11",
        "Programming Language :: Python :: 3.12",
    ],
)