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
        const date = new Date(record[key]);
        td.textContent = new Intl.DateTimeFormat('th-TH', {
          year: 'numeric', month: '2-digit', day: '2-digit',
          hour: '2-digit', minute: '2-digit', second: '2-digit',
          hour12: false, timeZone: 'Asia/Bangkok'
        }).format(date);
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
fileInput.addEventListener('change', () => {
  const file = fileInput.files && fileInput.files[0];
  importButton.disabled = !file;
  fileName.textContent = file ? file.name : 'ยังไม่ได้เลือกไฟล์';
  fileName.title = file ? file.name : '';
  showStatus(file ? 'พร้อมนำเข้าไฟล์ที่เลือก' : 'เลือกไฟล์ CSV หรือ XLSX เพื่อเริ่มนำเข้า');
});
importButton.addEventListener('click', async () => {
  const file = fileInput.files && fileInput.files[0];
  if (!file) {
    showStatus('กรุณาเลือกไฟล์ CSV หรือ XLSX ก่อน', 'error');
    return;
  }
  importButton.disabled = true;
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
    fileName.textContent = 'ยังไม่ได้เลือกไฟล์';
    fileName.title = '';
  } catch (error) {
    showStatus('นำเข้าไม่สำเร็จ: ' + error.message, 'error');
  } finally {
    fileInput.disabled = false;
    importButton.disabled = !fileInput.files || !fileInput.files.length;
    refreshButton.disabled = false;
  }
});
refreshButton.addEventListener('click', loadRecords);
loadRecords();
})();