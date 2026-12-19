from __future__ import annotations

from collections.abc import Mapping
from typing import Any, Self, TypeVar, cast

from attrs import define as _attrs_define
from attrs import field as _attrs_field
from typing_extensions import Self

from ..models.compare_freshness_status import CompareFreshnessStatus

T = TypeVar("T", bound="CompareFreshness")


@_attrs_define
class CompareFreshness:
    """Per-contract data freshness, present only when `freshness=true` is
    requested on GET /api/v1/compare. `gap_ledgers` is
    `reference_ledger - last_synced_ledger` (0 for the freshest contract
    on that network). Contracts are only compared with others on the same
    network. Entries without a known sync point report `status: unknown`
    with a null `gap_ledgers` and never influence the reference.

        Attributes:
            status (CompareFreshnessStatus):
            gap_ledgers (int | None):
            reference_ledger (int | None):
    """

    status: CompareFreshnessStatus
    gap_ledgers: int | None
    reference_ledger: int | None
    additional_properties: dict[str, Any] = _attrs_field(init=False, factory=dict)

    def to_dict(self) -> dict[str, Any]:
        status = self.status.value

        gap_ledgers: int | None
        gap_ledgers = self.gap_ledgers

        reference_ledger: int | None
        reference_ledger = self.reference_ledger

        field_dict: dict[str, Any] = {}
        field_dict.update(self.additional_properties)
        field_dict.update(
            {
                "status": status,
                "gap_ledgers": gap_ledgers,
                "reference_ledger": reference_ledger,
            }
        )

        return field_dict

    @classmethod
    def from_dict(cls, src_dict: Mapping[str, Any]) -> Self:
        d = dict(src_dict)
        status = CompareFreshnessStatus(d.pop("status"))

        def _parse_gap_ledgers(data: object) -> int | None:
            if data is None:
                return data
            return cast(int | None, data)

        gap_ledgers = _parse_gap_ledgers(d.pop("gap_ledgers"))

        def _parse_reference_ledger(data: object) -> int | None:
            if data is None:
                return data
            return cast(int | None, data)

        reference_ledger = _parse_reference_ledger(d.pop("reference_ledger"))

        compare_freshness = cls(
            status=status,
            gap_ledgers=gap_ledgers,
            reference_ledger=reference_ledger,
        )

        compare_freshness.additional_properties = d
        return compare_freshness

    @property
    def additional_keys(self) -> list[str]:
        return list(self.additional_properties.keys())

    def __getitem__(self, key: str) -> Any:
        return self.additional_properties[key]

    def __setitem__(self, key: str, value: Any) -> None:
        self.additional_properties[key] = value

    def __delitem__(self, key: str) -> None:
        del self.additional_properties[key]

    def __contains__(self, key: str) -> bool:
        return key in self.additional_properties
