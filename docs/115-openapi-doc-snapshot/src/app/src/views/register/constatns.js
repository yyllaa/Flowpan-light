import lodash from 'lodash';
export const enumPersonalCertType = [
    { value: 'sfz', label: '身份证' },
    { value: 'hz', label: '护照' },
    { value: 'passport_tw', label: '台湾居民来往大陆通行证' },
    { value: 'passport_hk', label: '香港居民来往内地通行证' },
    { value: 'passport_mo', label: '澳门居民来往内地通行证' },
]
export const localStorageKeys = {
    applyForm: `apply_form:${USER_ID}`,
    verifyForm: `verify_form:${USER_ID}`,
    verifyType: `verify_type:${USER_ID}`,
}
export const commonField = [
    {
        key: 'corp_name',
        label: '企业名称',
        type: 'text',
        placeholder: '请输入企业名称',
        maxlength: 50,
        required: true
    },
    {
        key: 'name',
        label: '品牌名',
        type: 'text',
        placeholder: '请输入产品品牌名称，例：115生活APP',
        maxlength: 15,
        required: true
    },
    {
        key: 'industry',
        label: '所属行业',
        type: 'text',
        placeholder: '请输入所属行业',
        maxlength: 15,
        required: true
    },
    {
        key: 'contact_name',
        label: '联系人',
        type: 'text',
        placeholder: '请输入联系人名称',
        maxlength: 15,
        required: true
    },
    {
        key: 'job',
        label: '职位',
        type: 'text',
        placeholder: '请输入职位名称',
        maxlength: 15,
        required: true
    },
    {
        key: 'contact_way',
        label: '联系方式',
        type: 'text',
        placeholder: '请输入微信号或者邮箱号',
        maxlength: 50,
        required: true
    },
    {
        key: 'mobile',
        label: '手机号',
        type: 'text',
        placeholder: '请输入联系手机号码',
        maxlength: 15,
        required: true
    },
    {
        key: 'api_desc',
        label: '意向对接的115生活API需求',
        type: 'text',
        placeholder: '请输入需求内容',
        maxlength: 500,
        required: true
    },
    {
        key: 'app_desc',
        label: '对接115生活OpenAPI的应用场景简述',
        type: 'textarea',
        placeholder: '例：产品为媒体库软件，支持直连网盘，自动归类合集',
        maxlength: 500,
        required: true
    },
    {
        key: 'target_user_scale',
        label: '目标用户体量',
        type: 'text',
        placeholder: '例：千万级用户',
        maxlength: 15,
        required: false
    },
    {
        key: 'target_user_desc',
        label: '目标用户简述',
        type: 'textarea',
        placeholder: '例：内容创作者、视频剪辑师、摄影师、技术爱好者',
        maxlength: 500,
        required: false
    },
    {
        key: 'icp_number',
        label: 'ICP备案号',
        type: 'text',
        placeholder: '例：京ICP备55555555号-*',
        maxlength: 50,
        required: false,
        desc: 'ICP备案号，就是网站的备案号码。 您提交的网站备案申请经工信部（及各地通信管理局）审核通过后，会下发一个号码，该号码即为“备案号。',
    },
]

export const applyFields = {
    1: commonField.map(item => item.key),
    2: [
        'contact_name', 'contact_way', 'mobile', 'api_desc', 'app_desc', 'target_user_scale', 'target_user_desc'
    ],
}

export const defaultForm = commonField.reduce((ans, item) => {
    ans[item.key] = '';
    return ans;
}, {})

export const commonVerifyPersonalField = [
    {
        key: 'id_name',
        label: '真实姓名',
        type: 'text',
        placeholder: '',
        maxlength: 15,
        required: true,
    },
    {
        key: 'personal_cert_type',
        label: '证件类型',
        type: 'select',
        readonly: true,
        placeholder: '',
        default: 'sfz',
        options: enumPersonalCertType,
        required: true
    },
    {
        key: 'id_number',
        label: '证件号码',
        type: 'text',
        placeholder: '',
        maxlength: 50,
        required: true
    },
    {
        key: 'cert_time',
        label: '有效日期',
        type: 'dateRange',
        placeholder: '选择证件有效期开始结束日期',
        placeholders: ['开始日期', '结束日期'],
        field: ['cert_start_at', 'cert_expired_at'],
        onValidate: (rawValue) => {
            if (!rawValue['cert_start_at']) {
                return '有效日期开始时间为空';
            }
            if (!rawValue['cert_expired_at']) {
                return '有效日期结束时间为空';
            }
        },
        onRestore: (rawValue) => {
            const timeFormat = 'yyyy-MM-dd';
            if(rawValue['cert_expired_at'] == 1) {
                return {
                    cert_start_at: oofUtil.date.format(new Date(rawValue['cert_start_at'] * 1000), timeFormat),
                    cert_expired_at: 1
                }
            }
            return {
                cert_start_at: oofUtil.date.format(new Date(rawValue['cert_start_at'] * 1000), timeFormat),
                cert_expired_at: oofUtil.date.format(new Date(rawValue['cert_expired_at'] * 1000), timeFormat)
            }
        },
        onValue: (rawValue) => {
            const timeFormat = 'yyyy-MM-dd';
            if(rawValue['cert_expired_at'] == 1) {
                return {
                    cert_start_at: oofUtil.date.fromString(rawValue['cert_start_at'], timeFormat).getTime() / 1000,
                    cert_expired_at: 1,
                }
            }
            return {
                cert_start_at: oofUtil.date.fromString(rawValue['cert_start_at'], timeFormat).getTime() / 1000,
                cert_expired_at: oofUtil.date.fromString(rawValue['cert_expired_at'], timeFormat).getTime() / 1000,
            }
        },
        onRenderValue: (rawValue) => {
            let startText = '';
            let endText = ''
            const timeFormat = 'yyyy-MM-dd';
            const outTimeFormat = 'yyyy年MM月dd日';
            if (rawValue['cert_start_at']) {
                const st = oofUtil.date.fromString(rawValue['cert_start_at'], timeFormat);
                startText = oofUtil.date.format(st, outTimeFormat);
            }  else {
                startText = '';
            } 
            if(rawValue['cert_expired_at'] == 1) {
                endText = '长期有效'
            } else if(rawValue['cert_expired_at']){
                const et = oofUtil.date.fromString(rawValue['cert_expired_at'], timeFormat);
                endText = oofUtil.date.format(et, outTimeFormat)
            } else {
                endText = '';
            }
            return {
                cert_start_at: startText,
                cert_expired_at: endText
            }
        },
        required: true
    },
    {
        key: 'img',
        label: '证件照片',
        dlClass: 'dt-align-top',
        type: 'personal_img',
        placeholder: '',
        default: {
            thumb_key: '',
            thumb_url: '',
        },
        field: ['id_img_front', 'id_img_back', 'id_img_real'],
        labels: ['身份证人像面照片', '身份证国徽面照片', '手持身份证'],
        onValidate: (rawValue) => {
            if (!lodash.get(rawValue, 'id_img_front.thumb_key')) {
                return '身份证人像面照片为空';
            }
            if (!lodash.get(rawValue, 'id_img_back.thumb_key')) {
                return '身份证国徽面照片为空';
            }
            if (!lodash.get(rawValue, 'id_img_real.thumb_key')) {
                return '手持身份证照片为空';
            }
        },
        onRestore: (rawValue) => {
            const idImg = String(lodash.get(rawValue, 'id_img_key', '')).split(',').filter(i => !!i)
            function safeImg(key) {
                if (!key) return '';
                return `//aq.115.com/index/image?key=${key}`
            }
            return {
                id_img_front: {
                    thumb_key: lodash.get(idImg, '0', ''),
                    thumb_url: safeImg(lodash.get(idImg, '0', ''))
                },
                id_img_back: {
                    thumb_key: lodash.get(idImg, '1', ''),
                    thumb_url: safeImg(lodash.get(idImg, '1', ''))
                },
                id_img_real: {
                    thumb_key: lodash.get(idImg, '2', ''),
                    thumb_url: safeImg(lodash.get(idImg, '2', ''))
                }
            }
        },
        onValue: (rawValue) => {
            return {
                id_img_key: [
                    lodash.get(rawValue, 'id_img_front.thumb_key'),
                    lodash.get(rawValue, 'id_img_back.thumb_key'),
                    lodash.get(rawValue, 'id_img_real.thumb_key'),
                ].filter(i => !!i).join(','),
            }
        },
        required: true
    },
]

const buildDefault = (f) => {
    return f.reduce((ans, item) => {
        if (item.field && item.field.length) {
            item.field.forEach((i) => {
                ans[i] = item.default ? lodash.cloneDeep(item.default) : '';
            })
        } else {
            ans[item.key] = item.default ? lodash.cloneDeep(item.default) : '';
        }
        return ans;
    }, {})
}

export const commonVerifyCompanyField = [
    {
        key: 'corp_contact_way',
        label: '企业负责人联系方式',
        type: 'text',
        placeholder: '邮箱/手机号码',
        maxlength: 50,
        required: true,
    },
    {
        key: 'id_name',
        label: '企业负责人/法人姓名',
        type: 'text',
        placeholder: '请输入真实姓名',
        maxlength: 15,
        required: true
    },
    {
        key: 'id_number',
        label: '企业负责人/法人身份证号码',
        type: 'text',
        placeholder: '请输入身份证号码',
        maxlength: 50,
        required: true
    },
    {
        key: 'cert_time',
        label: '企业负责人/法人身份证有效期',
        type: 'dateRange',
        placeholder: '选择证件有效期开始结束日期',
        placeholders: ['开始日期', '结束日期'],
        field: ['cert_start_at', 'cert_expired_at'],
        onValidate: (rawValue) => {
            if (!rawValue['cert_start_at']) {
                return '有效日期开始时间为空';
            }
            if (!rawValue['cert_expired_at']) {
                return '有效日期结束时间为空';
            }
        },
        onRestore: (rawValue) => {
            const timeFormat = 'yyyy-MM-dd';
            if(rawValue['cert_expired_at'] == 1) {
                return {
                    cert_start_at: oofUtil.date.format(new Date(rawValue['cert_start_at'] * 1000), timeFormat),
                    cert_expired_at: 1
                }
            }
            return {
                cert_start_at: oofUtil.date.format(new Date(rawValue['cert_start_at'] * 1000), timeFormat),
                cert_expired_at: oofUtil.date.format(new Date(rawValue['cert_expired_at'] * 1000), timeFormat)
            }
        },
        onValue: (rawValue) => {
            const timeFormat = 'yyyy-MM-dd';
            if(rawValue['cert_expired_at'] == 1) {
                return {
                    cert_start_at: oofUtil.date.fromString(rawValue['cert_start_at'], timeFormat).getTime() / 1000,
                    cert_expired_at: 1,
                }
            }
            return {
                cert_start_at: oofUtil.date.fromString(rawValue['cert_start_at'], timeFormat).getTime() / 1000,
                cert_expired_at: oofUtil.date.fromString(rawValue['cert_expired_at'], timeFormat).getTime() / 1000
            }
        },
        onRenderValue: (rawValue) => {
            let startText = '';
            let endText = ''
            const timeFormat = 'yyyy-MM-dd';
            const outTimeFormat = 'yyyy年MM月dd日';
            if (rawValue['cert_start_at']) {
                const st = oofUtil.date.fromString(rawValue['cert_start_at'], timeFormat);
                startText = oofUtil.date.format(st, outTimeFormat);
            }  else {
                startText = '';
            } 
            if(rawValue['cert_expired_at'] == 1) {
                endText = '长期有效'
            } else if(rawValue['cert_expired_at']){
                const et = oofUtil.date.fromString(rawValue['cert_expired_at'], timeFormat);
                endText = oofUtil.date.format(et, outTimeFormat)
            } else {
                endText = '';
            }
            return {
                cert_start_at: startText,
                cert_expired_at: endText
            }
        },
        required: true
    },
    {
        key: 'cimg',
        label: '上传提供证件信息',
        dlClass: 'dt-align-top',
        type: 'company_img',
        placeholder: '',
        default: {
            thumb_key: '',
            thumb_url: '',
        },
        field: ['id_img_front', 'id_img_back', 'corp_license'],
        labels: ['身份证人像面照片', '身份证国徽面照片', '企业营业执照'],
        onValidate: (rawValue) => {
            if (!lodash.get(rawValue, 'id_img_front.thumb_key')) {
                return '身份证人像面照片为空';
            }
            if (!lodash.get(rawValue, 'id_img_back.thumb_key')) {
                return '身份证国徽面照片为空';
            }
            if (!lodash.get(rawValue, 'corp_license.thumb_key')) {
                return '企业营业执照为空';
            }
        },
        onRestore: (rawValue) => {
            const idImg = String(lodash.get(rawValue, 'id_img_key', '')).split(',').filter(i => !!i)
            function safeImg(key) {
                if (!key) return '';
                return `//aq.115.com/index/image?key=${key}`
            }
            return {
                id_img_front: {
                    thumb_key: lodash.get(idImg, '0', ''),
                    thumb_url: safeImg(lodash.get(idImg, '0', ''))
                },
                id_img_back: {
                    thumb_key: lodash.get(idImg, '1', ''),
                    thumb_url: safeImg(lodash.get(idImg, '1', ''))
                },
                corp_license: {
                    thumb_key: lodash.get(rawValue, 'corp_license_key', ''),
                    thumb_url: safeImg(lodash.get(rawValue, 'corp_license_key', ''))
                }
            }
        },
        onValue: (rawValue) => {
            return {
                id_img_key: [
                    lodash.get(rawValue, 'id_img_front.thumb_key'),
                    lodash.get(rawValue, 'id_img_back.thumb_key'),
                ].filter(i => !!i).join(','),
                corp_license_key: lodash.get(rawValue, 'corp_license.thumb_key')
            }
        },
        required: true
    },
    {
        key: 'corp_uscc',
        label: '统一社会信用代码',
        type: 'text',
        placeholder: '例：京ICP备55555555号-*',
        maxlength: 50,
        required: true,
        desc: "统一社会信用代码是企业、个体工商户等市场主体在注册登记时获得的18位唯一识别码，用于身份认证和信息关联，请你准确填写以便完成认证。"
    },
]

export const defaultPersonalVerifyForm = buildDefault(commonVerifyPersonalField)
export const defaultCompanyVerifyForm = buildDefault(commonVerifyCompanyField)


export const isEmptyForm = (formData) => {
    return Object.keys(formData).every(key => {
        if (lodash.isObject(formData[key])) return isEmptyForm(formData[key]);
        return formData[key] === undefined || formData[key] === null || formData[key] === ''
    })
}