from heracles.v1 import topology_pb2 as _topology_pb2
from google.protobuf.internal import containers as _containers
from google.protobuf import descriptor as _descriptor
from google.protobuf import message as _message
from collections.abc import Iterable as _Iterable, Mapping as _Mapping
from typing import ClassVar as _ClassVar, Optional as _Optional, Union as _Union

DESCRIPTOR: _descriptor.FileDescriptor

class ListTutorialsRequest(_message.Message):
    __slots__ = ()
    def __init__(self) -> None: ...

class ListTutorialsResponse(_message.Message):
    __slots__ = ("sections",)
    SECTIONS_FIELD_NUMBER: _ClassVar[int]
    sections: _containers.RepeatedCompositeFieldContainer[TutorialSection]
    def __init__(self, sections: _Optional[_Iterable[_Union[TutorialSection, _Mapping]]] = ...) -> None: ...

class TutorialSection(_message.Message):
    __slots__ = ("id", "title", "description", "chapters")
    ID_FIELD_NUMBER: _ClassVar[int]
    TITLE_FIELD_NUMBER: _ClassVar[int]
    DESCRIPTION_FIELD_NUMBER: _ClassVar[int]
    CHAPTERS_FIELD_NUMBER: _ClassVar[int]
    id: str
    title: str
    description: str
    chapters: _containers.RepeatedCompositeFieldContainer[TutorialChapter]
    def __init__(self, id: _Optional[str] = ..., title: _Optional[str] = ..., description: _Optional[str] = ..., chapters: _Optional[_Iterable[_Union[TutorialChapter, _Mapping]]] = ...) -> None: ...

class TutorialChapter(_message.Message):
    __slots__ = ("slug", "title", "subtitle", "topics", "minutes")
    SLUG_FIELD_NUMBER: _ClassVar[int]
    TITLE_FIELD_NUMBER: _ClassVar[int]
    SUBTITLE_FIELD_NUMBER: _ClassVar[int]
    TOPICS_FIELD_NUMBER: _ClassVar[int]
    MINUTES_FIELD_NUMBER: _ClassVar[int]
    slug: str
    title: str
    subtitle: str
    topics: _containers.RepeatedScalarFieldContainer[str]
    minutes: int
    def __init__(self, slug: _Optional[str] = ..., title: _Optional[str] = ..., subtitle: _Optional[str] = ..., topics: _Optional[_Iterable[str]] = ..., minutes: _Optional[int] = ...) -> None: ...

class GetChapterRequest(_message.Message):
    __slots__ = ("slug",)
    SLUG_FIELD_NUMBER: _ClassVar[int]
    slug: str
    def __init__(self, slug: _Optional[str] = ...) -> None: ...

class GetChapterResponse(_message.Message):
    __slots__ = ("markdown", "images")
    class ImagesEntry(_message.Message):
        __slots__ = ("key", "value")
        KEY_FIELD_NUMBER: _ClassVar[int]
        VALUE_FIELD_NUMBER: _ClassVar[int]
        key: str
        value: bytes
        def __init__(self, key: _Optional[str] = ..., value: _Optional[bytes] = ...) -> None: ...
    MARKDOWN_FIELD_NUMBER: _ClassVar[int]
    IMAGES_FIELD_NUMBER: _ClassVar[int]
    markdown: str
    images: _containers.ScalarMap[str, bytes]
    def __init__(self, markdown: _Optional[str] = ..., images: _Optional[_Mapping[str, bytes]] = ...) -> None: ...

class GetTemplateRequest(_message.Message):
    __slots__ = ("template_id",)
    TEMPLATE_ID_FIELD_NUMBER: _ClassVar[int]
    template_id: str
    def __init__(self, template_id: _Optional[str] = ...) -> None: ...
