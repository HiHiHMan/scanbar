(() => {
'use strict';
const $ = id => document.getElementById(id);
const fileInput = $('transferImportFile');
const fileName = $('transferImportFileName');
const importButton = $('transferImportButton');
const refreshButton = $('refreshTransferRecords');
const status = $('transferImportStatus');
const count = $('transferRecordCount');
const tbody = $('transferRecordsBody');

function showStatus(message, state = '') {
  status.textContent = message;
  status.dataset.state = state;
}
function showTableMessage(message, isError = false) {
  tbody.replaceChildren();
  const tr = document.createElement('tr');
  const td = document.createElement('td');
  td.colSpan = 6;
  td.className = 'table-message' + (isError ? ' error' : '');
  td.textContent = message;
  tr.appendChild(td);
  tbody.appendChild(tr);
}
async function request(url, options) {
  const response = await fetch(url, options);
  const payload = await response.json().catch(() => ({}));
  if (!response.ok) throw new Error(payload.error || 'API request failed');
  return payload;
}
function renderRecords(records) {
  tbody.replaceChildren();
  if (!records.length) {
    showTableMessage('ยังไม่มีข้อมูลในตาราง');
    return;
  }
  records.forEach(record => {
    const tr = document.createElement('tr');
    ['ProductID', 'Description', 'Wh', 'Location', 'Qty', 'ImportDate'].forEach(key => {
      const td = document.createElement('td');
      if (key === 'ImportDate' && record[key]) {
        const value = String(record[key]);
        const match = value.match(/^(\d{4})-(\d{2})-(\d{2})[T ](\d{2}):(\d{2}):(\d{2})/);
        if (match) {
          const date = new Date(Date.UTC(
            Number(match[1]), Number(match[2]) - 1, Number(match[3]),
            Number(match[4]), Number(match[5]), Number(match[6])
          ));
          td.textContent = new Intl.DateTimeFormat('th-TH', {
            year: 'numeric', month: '2-digit', day: '2-digit',
            hour: '2-digit', minute: '2-digit', second: '2-digit',
            hour12: false, timeZone: 'UTC'
          }).format(date);
        } else {
          td.textContent = value;
        }
        td.className = 'import-date-cell';
      } else {
        td.textContent = record[key] == null ? '' : String(record[key]);
      }
      tr.appendChild(td);
    });
    tbody.appendChild(tr);
  });
}
async function loadRecords() {
  count.textContent = 'กำลังโหลดข้อมูล…';
  showTableMessage('กำลังโหลดข้อมูล…');
  refreshButton.disabled = true;
  try {
    const result = await request('/api/label-transfer/records');
    const records = Array.isArray(result.data) ? result.data : [];
    renderRecords(records);
    count.textContent = 'แสดง ' + records.length + ' จากสูงสุด 30 รายการ';
    return true;
  } catch (error) {
    count.textContent = 'โหลดข้อมูลไม่สำเร็จ';
    showTableMessage(error.message, true);
    return false;
  } finally {
    refreshButton.disabled = false;
  }
}
function syncSelectedFile() {
  const file = fileInput.files && fileInput.files[0];
  importButton.disabled = !file;
  importButton.classList.toggle('is-ready', Boolean(file));
  fileName.textContent = file ? file.name : 'ยังไม่ได้เลือกไฟล์ · วางไฟล์ได้';
  fileName.title = file ? file.name : '';
  showStatus(file ? 'พร้อมนำเข้า: ' + file.name : 'เลือกหรือวางไฟล์ CSV / XLSX เพื่อเริ่มนำเข้า', file ? 'ready' : '');
}
fileInput.addEventListener('change', syncSelectedFile);

const dropZone = $('transferFileDropZone');
['dragenter', 'dragover'].forEach(eventName => {
  dropZone.addEventListener(eventName, event => {
    event.preventDefault();
    if (!fileInput.disabled) dropZone.classList.add('is-dragover');
  });
});
['dragleave', 'dragend'].forEach(eventName => {
  dropZone.addEventListener(eventName, () => dropZone.classList.remove('is-dragover'));
});
dropZone.addEventListener('drop', event => {
  event.preventDefault();
  dropZone.classList.remove('is-dragover');
  if (fileInput.disabled) return;
  const droppedFile = event.dataTransfer && event.dataTransfer.files && event.dataTransfer.files[0];
  if (!droppedFile) return;
  const transfer = new DataTransfer();
  transfer.items.add(droppedFile);
  fileInput.files = transfer.files;
  syncSelectedFile();
});
importButton.addEventListener('click', async () => {
  const file = fileInput.files && fileInput.files[0];
  if (!file) {
    showStatus('กรุณาเลือกไฟล์ CSV หรือ XLSX ก่อน', 'error');
    return;
  }
  importButton.disabled = true;
  importButton.classList.remove('is-ready');
  fileInput.disabled = true;
  refreshButton.disabled = true;
  showStatus('กำลังนำเข้า ' + file.name + '…');
  try {
    const form = new FormData();
    form.append('file', file);
    const result = await request('/api/label-transfer/import', { method: 'POST', body: form });
    await loadRecords();
    showStatus('นำเข้าสำเร็จ ' + result.inserted + ' รายการ', 'success');
    fileInput.value = '';
    fileName.textContent = 'ยังไม่ได้เลือกไฟล์ · วางไฟล์ได้';
    fileName.title = '';
    importButton.classList.remove('is-ready');
  } catch (error) {
    showStatus('นำเข้าไม่สำเร็จ: ' + error.message, 'error');
  } finally {
    fileInput.disabled = false;
    importButton.disabled = !fileInput.files || !fileInput.files.length;
    importButton.classList.toggle('is-ready', Boolean(fileInput.files && fileInput.files.length));
    refreshButton.disabled = false;
  }
});
refreshButton.addEventListener('click', loadRecords);
loadRecords();
})();