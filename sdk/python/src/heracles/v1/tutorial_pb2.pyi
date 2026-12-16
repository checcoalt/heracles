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
    __slots__ = ("slug", "title", "subtitle", "topics", "markdown")
    SLUG_FIELD_NUMBER: _ClassVar[int]
    TITLE_FIELD_NUMBER: _ClassVar[int]
    SUBTITLE_FIELD_NUMBER: _ClassVar[int]
    TOPICS_FIELD_NUMBER: _ClassVar[int]
    MARKDOWN_FIELD_NUMBER: _ClassVar[int]
    slug: str
    title: str
    subtitle: str
    topics: _containers.RepeatedScalarFieldContainer[str]
    markdown: str
    def __init__(self, slug: _Optional[str] = ..., title: _Optional[str] = ..., subtitle: _Optional[str] = ..., topics: _Optional[_Iterable[str]] = ..., markdown: _Optional[str] = ...) -> None: ...

class GetChapterImagesRequest(_message.Message):
    __slots__ = ("slug",)
    SLUG_FIELD_NUMBER: _ClassVar[int]
    slug: str
    def __init__(self, slug: _Optional[str] = ...) -> None: ...

class GetChapterImagesResponse(_message.Message):
    __slots__ = ("images",)
    IMAGES_FIELD_NUMBER: _ClassVar[int]
    images: _containers.RepeatedCompositeFieldContainer[TutorialImage]
    def __init__(self, images: _Optional[_Iterable[_Union[TutorialImage, _Mapping]]] = ...) -> None: ...

class TutorialImage(_message.Message):
    __slots__ = ("name", "media_type", "content")
    NAME_FIELD_NUMBER: _ClassVar[int]
    MEDIA_TYPE_FIELD_NUMBER: _ClassVar[int]
    CONTENT_FIELD_NUMBER: _ClassVar[int]
    name: str
    media_type: str
    content: bytes
    def __init__(self, name: _Optional[str] = ..., media_type: _Optional[str] = ..., content: _Optional[bytes] = ...) -> None: ...

class GetTemplateRequest(_message.Message):
    __slots__ = ("template_id",)
    TEMPLATE_ID_FIELD_NUMBER: _ClassVar[int]
    template_id: str
    def __init__(self, template_id: _Optional[str] = ...) -> None: ...

class GetTemplateResponse(_message.Message):
    __slots__ = ("name", "description", "icon", "topology")
    NAME_FIELD_NUMBER: _ClassVar[int]
    DESCRIPTION_FIELD_NUMBER: _ClassVar[int]
    ICON_FIELD_NUMBER: _ClassVar[int]
    TOPOLOGY_FIELD_NUMBER: _ClassVar[int]
    name: str
    description: str
    icon: str
    topology: _topology_pb2.Topology
    def __init__(self, name: _Optional[str] = ..., description: _Optional[str] = ..., icon: _Optional[str] = ..., topology: _Optional[_Union[_topology_pb2.Topology, _Mapping]] = ...) -> None: ...
