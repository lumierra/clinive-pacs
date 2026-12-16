"""Server MPPS (Modality Performed Procedure Step) untuk Bridge Radiologi.

DCMTK tidak menyediakan server MPPS, jadi bagian kecil ini memakai pynetdicom.
Alat mengirim N-CREATE ("mulai difoto") dan N-SET ("selesai"/"dibatalkan").
Setiap kejadian ditulis sebagai file JSON di <dir>/events; bridge (Go) membacanya.
Status terakhir tiap MPPS disimpan di <dir>/state agar N-SET tetap bisa diproses
walau server sempat restart di antara N-CREATE dan N-SET.
"""

import argparse
import json
import logging
import os
import tempfile
import time

from pydicom.dataset import Dataset
from pynetdicom import AE, evt
from pynetdicom.sop_class import ModalityPerformedProcedureStep, Verification

log = logging.getLogger("mpps")

STATUS_VALID = {"IN PROGRESS", "COMPLETED", "DISCONTINUED"}


def atomic_write(path, data):
    d = os.path.dirname(path)
    fd, tmp = tempfile.mkstemp(dir=d, prefix=".tmp-")
    with os.fdopen(fd, "w") as f:
        json.dump(data, f)
        f.flush()
        os.fsync(f.fileno())
    os.replace(tmp, path)


def summarize(ds):
    """Ambil field penting dari dataset MPPS."""
    out = {}
    if "PerformedProcedureStepStatus" in ds:
        out["status"] = str(ds.PerformedProcedureStepStatus).strip()
    for key, attr in (("patient_id", "PatientID"), ("patient_name", "PatientName"), ("modality", "Modality"),
                      ("start_date", "PerformedProcedureStepStartDate"), ("start_time", "PerformedProcedureStepStartTime"),
                      ("end_date", "PerformedProcedureStepEndDate"), ("end_time", "PerformedProcedureStepEndTime"),
                      ("station_ae", "PerformedStationAETitle"),
                      ("discontinue_reason", "PerformedProcedureStepDiscontinuationReasonCodeSequence")):
        if attr in ds:
            v = ds[attr].value
            if attr.endswith("Sequence"):
                v = str(v[0].CodeMeaning) if len(v) and "CodeMeaning" in v[0] else ""
            out[key] = str(v).strip()
    if "ScheduledStepAttributesSequence" in ds and len(ds.ScheduledStepAttributesSequence):
        item = ds.ScheduledStepAttributesSequence[0]
        for key, attr in (("accession", "AccessionNumber"), ("study_uid", "StudyInstanceUID"),
                          ("sps_id", "ScheduledProcedureStepID")):
            if attr in item:
                out[key] = str(item[attr].value).strip()
    if "PerformedSeriesSequence" in ds:
        out["jumlah_series"] = len(ds.PerformedSeriesSequence)
    return out


def kontak(event, aksi):
    """Baris log yang dibaca bridge untuk halaman Perangkat."""
    a = event.assoc

    def bersih(v):
        v = (v.decode(errors="replace") if isinstance(v, bytes) else str(v or "")).strip()
        return v.replace(" ", "_") or "-"

    alamat = bersih(getattr(a.requestor, "address", ""))
    log.info("KONTAK mpps %s %s %s %s", alamat, bersih(a.requestor.ae_title), bersih(a.acceptor.ae_title), aksi)


def on_echo(event):
    kontak(event, "echo")
    return 0x0000


class Server:
    def __init__(self, folder):
        self.events = os.path.join(folder, "events")
        self.state = os.path.join(folder, "state")
        os.makedirs(self.events, exist_ok=True)
        os.makedirs(self.state, exist_ok=True)

    def state_path(self, uid):
        safe = "".join(c for c in uid if c.isdigit() or c == ".")
        return os.path.join(self.state, safe + ".json")

    def load(self, uid):
        try:
            with open(self.state_path(uid)) as f:
                return json.load(f)
        except FileNotFoundError:
            return None

    def emit(self, kind, uid, info, calling_ae):
        info = dict(info)
        info.update({"event": kind, "sop_uid": uid, "calling_ae": calling_ae, "waktu": time.time()})
        atomic_write(self.state_path(uid), info)
        name = "%d-%s-%s.json" % (time.time_ns(), kind, uid[-24:])
        atomic_write(os.path.join(self.events, name), info)
        log.info("MPPS %s %s status=%s accession=%s", kind, uid, info.get("status"), info.get("accession"))

    def on_create(self, event):
        req = event.request
        uid = req.AffectedSOPInstanceUID
        if uid is None:
            return 0x0106, None  # Invalid attribute value
        if self.load(uid) is not None:
            return 0x0111, None  # Duplicate SOP Instance
        ds = event.attribute_list
        info = summarize(ds)
        if info.get("status") != "IN PROGRESS":
            return 0x0106, None  # N-CREATE wajib berstatus IN PROGRESS
        self.emit("create", uid, info, event.assoc.requestor.ae_title)
        kontak(event, "create")
        ds.SOPClassUID = ModalityPerformedProcedureStep
        ds.SOPInstanceUID = uid
        return 0x0000, ds

    def on_set(self, event):
        req = event.request
        uid = req.RequestedSOPInstanceUID
        prev = self.load(uid)
        if prev is None:
            return 0x0112, None  # No such SOP Instance
        if prev.get("status") in ("COMPLETED", "DISCONTINUED"):
            return 0x0110, None  # Processing failure: sudah final
        mod = event.modification_list
        info = dict(prev)
        info.update({k: v for k, v in summarize(mod).items() if v != ""})
        if info.get("status") not in STATUS_VALID:
            return 0x0106, None
        self.emit("set", uid, info, event.assoc.requestor.ae_title)
        kontak(event, "set")
        ds = Dataset()
        ds.SOPClassUID = ModalityPerformedProcedureStep
        ds.SOPInstanceUID = uid
        return 0x0000, ds


def main():
    p = argparse.ArgumentParser()
    p.add_argument("--ae", default="BRIDGE")
    p.add_argument("--port", type=int, default=11114)
    p.add_argument("--dir", required=True)
    a = p.parse_args()
    logging.basicConfig(level=logging.INFO, format="%(levelname)s %(message)s")
    logging.getLogger("pynetdicom").setLevel(logging.WARNING)

    srv = Server(a.dir)
    ae = AE(ae_title=a.ae)
    ae.add_supported_context(ModalityPerformedProcedureStep)
    ae.add_supported_context(Verification)
    handlers = [(evt.EVT_N_CREATE, srv.on_create), (evt.EVT_N_SET, srv.on_set), (evt.EVT_C_ECHO, on_echo)]
    log.info("server MPPS berjalan AE=%s port=%d", a.ae, a.port)
    ae.start_server(("0.0.0.0", a.port), evt_handlers=handlers, block=True)


if __name__ == "__main__":
    main()
