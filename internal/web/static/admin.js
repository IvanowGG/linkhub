// linkhub admin: drag-and-drop reordering and live preview refresh.
(function () {
  function reloadPreview() {
    var frame = document.getElementById('preview');
    if (frame) frame.contentWindow.location.reload();
  }
  document.body.addEventListener('links-changed', reloadPreview);
  document.body.addEventListener('profile-saved', reloadPreview);

  var dragged = null;

  document.addEventListener('dragstart', function (e) {
    var row = e.target.closest && e.target.closest('.link-row[draggable]');
    if (!row) return;
    dragged = row;
    row.classList.add('dragging');
    e.dataTransfer.effectAllowed = 'move';
    e.dataTransfer.setData('text/plain', row.dataset.id);
  });

  document.addEventListener('dragover', function (e) {
    var row = e.target.closest && e.target.closest('.link-row');
    if (!dragged || !row || row === dragged) return;
    e.preventDefault();
    document.querySelectorAll('.drop-target').forEach(function (el) {
      el.classList.remove('drop-target');
    });
    row.classList.add('drop-target');
    var rect = row.getBoundingClientRect();
    var after = e.clientY > rect.top + rect.height / 2;
    row.parentNode.insertBefore(dragged, after ? row.nextSibling : row);
  });

  document.addEventListener('dragend', function () {
    if (!dragged) return;
    dragged.classList.remove('dragging');
    document.querySelectorAll('.drop-target').forEach(function (el) {
      el.classList.remove('drop-target');
    });
    var ids = Array.prototype.map.call(document.querySelectorAll('#links .link-row'), function (el) {
      return el.dataset.id;
    });
    dragged = null;
    htmx.ajax('POST', '/admin/links/order', {
      target: '#links-panel',
      swap: 'outerHTML',
      values: { id: ids },
    });
  });
})();
